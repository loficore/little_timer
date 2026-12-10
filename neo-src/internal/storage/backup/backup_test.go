package backup

// swapDatabase 的还原安全测试。
//
// 还原是"整库替换"：关连接 → 删旧 WAL sidecar → rename 覆盖主库 → 重开。
// WAL 模式下主库旁边有 -wal / -shm 两个 sidecar；旧 sidecar 若不删，下次
// 打开会被重放到还原出来的库上（异常退出或还有连接没关时会留下它们）。
//
// 三个测试分工：
//   - RemovesStaleWALSidecars：严格守住"替换后主库旁没有旧 sidecar"。断言
//     不经过"重开连接"这一步，见该测试注释。
//   - StaleWALContentNotReplayed：贴近生产的端到端场景（同一个库关→换→开），
//     检查旧内容没被沿用；它对"重开连接怎么处理 -wal"敏感，只是补充。
//   - DeletesSidecarsBeforeRename：钉住删除与 rename 的先后。

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"little-timer/internal/storage"
)

// newValidSQLiteFile 在 path 上生成一个合法的 SQLite 库，用作还原源。
// swapDatabase 会把它 rename 成主库并重跑迁移；垃圾字节会在迁移时报
// "file is not a database"，走不完交换流程。
func newValidSQLiteFile(t *testing.T, path string) {
	t.Helper()
	m := storage.NewSqliteManager().Init(path)
	if err := m.Open(); err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	if err := m.Migrate(); err != nil {
		t.Fatalf("migrate %s: %v", path, err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("close %s: %v", path, err)
	}
	// 清掉这个辅助库留下的 sidecar，别把噪音带进被测目录。
	for _, suf := range []string{"-wal", "-shm"} {
		if err := os.Remove(path + suf); err != nil && !os.IsNotExist(err) {
			t.Fatalf("clean sidecar %s%s: %v", path, suf, err)
		}
	}
}

// TestSwapDatabase_RemovesStaleWALSidecars 是"还原前删旧 sidecar"的主回归测试。
//
// 断言刻意不依赖"swap 后重开的连接不写库"：SQLite 重开时重建或截断 -wal
// 会让"内容里没有旧标记"一类的断言假绿（删除逻辑删掉也能绿）。这里让
// BackupManager 的连接指向**另一个**库文件，swapDatabase 里的 Close/Open/
// Migrate 因此不会碰 dbPath 旁的 sidecar——swap 返回后 dbPath-wal /
// dbPath-shm 是否存在，完全由删除逻辑决定，断言是硬性的"不存在"。
// 删除逻辑一旦被移除（或挪到 rename 之后又被重开掩盖），这条断言必红。
func TestSwapDatabase_RemovesStaleWALSidecars(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	// 被测主库先是个合法的库，还原后会被 src 整体替换。
	newValidSQLiteFile(t, dbPath)
	oldMain, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("stat main db: %v", err)
	}

	// 连接指向另一个文件：重开连接只影响它，掩盖不了 dbPath 旁 sidecar 的命运。
	connPath := filepath.Join(dir, "connection.db")
	sqliteMgr := storage.NewSqliteManager().Init(connPath)
	if err := sqliteMgr.Open(); err != nil {
		t.Fatalf("open connection db: %v", err)
	}
	t.Cleanup(func() { _ = sqliteMgr.Close() })

	mgr, err := NewLocal(sqliteMgr, dbPath, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("new backup manager: %v", err)
	}

	// 造"旧 WAL 残留"：内容是垃圾字节。
	for _, suf := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(dbPath+suf, []byte("stale"+suf+" bytes"), 0o600); err != nil {
			t.Fatalf("write stale %s: %v", suf, err)
		}
	}

	restored := filepath.Join(dir, "restored.db")
	newValidSQLiteFile(t, restored)
	restoredInfo, err := os.Stat(restored)
	if err != nil {
		t.Fatalf("stat restored: %v", err)
	}

	if err := mgr.swapDatabase(restored); err != nil {
		t.Fatalf("swapDatabase: %v", err)
	}

	// 关键断言：swap 期间没有任何连接指向 dbPath，sidecar 若还在只能是没删。
	for _, suf := range []string{"-wal", "-shm"} {
		if _, err := os.Lstat(dbPath + suf); !os.IsNotExist(err) {
			t.Fatalf("stale %s still exists after swap (stat err=%v); swapDatabase 没删旧 sidecar", suf, err)
		}
	}

	// 主库确实被还原源整体替换（rename 生效），而不是原样留着。
	newMain, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("stat main db after swap: %v", err)
	}
	if os.SameFile(newMain, oldMain) {
		t.Fatal("main db still the pre-swap file; rename did not happen")
	}
	if !os.SameFile(newMain, restoredInfo) {
		t.Fatal("main db is not the restored file; rename did not happen")
	}

	// 删 sidecar 没有伤到还原出来的库：能打开、迁移幂等、integrity_check ok。
	verify := storage.NewSqliteManager().Init(dbPath)
	if err := verify.Open(); err != nil {
		t.Fatalf("open restored main db: %v", err)
	}
	t.Cleanup(func() { _ = verify.Close() })
	if err := verify.Migrate(); err != nil {
		t.Fatalf("migrate restored main db: %v", err)
	}
	var integrity string
	if err := verify.DB().QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil {
		t.Fatalf("integrity_check: %v", err)
	}
	if integrity != "ok" {
		t.Fatalf("integrity_check = %q, want ok", integrity)
	}
}

// TestSwapDatabase_StaleWALContentNotReplayed 是贴近生产的端到端场景：同一个
// 库文件关连接 → 换库 → 重开。检查重开后 -wal/-shm 里读不到植入的旧字节。
//
// 这条对 SQLite 重开时怎么处理 -wal 敏感（重建/截断都会让标记消失），所以
// 只作补充；严格守住删除的是 TestSwapDatabase_RemovesStaleWALSidecars。
func TestSwapDatabase_StaleWALContentNotReplayed(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	sqliteMgr := storage.NewSqliteManager().Init(dbPath)
	if err := sqliteMgr.Open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = sqliteMgr.Close() })

	mgr, err := NewLocal(sqliteMgr, dbPath, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("new backup manager: %v", err)
	}

	// 造"旧 WAL 残留"：内容是垃圾字节。
	staleWAL := []byte("stale wal bytes")
	staleSHM := []byte("stale shm bytes")
	if err := os.WriteFile(dbPath+"-wal", staleWAL, 0o600); err != nil {
		t.Fatalf("write stale wal: %v", err)
	}
	if err := os.WriteFile(dbPath+"-shm", staleSHM, 0o600); err != nil {
		t.Fatalf("write stale shm: %v", err)
	}

	restored := filepath.Join(dir, "restored.db")
	newValidSQLiteFile(t, restored)
	if err := mgr.swapDatabase(restored); err != nil {
		t.Fatalf("swapDatabase: %v", err)
	}

	// -wal 里还能读到旧字节 = 旧 WAL 会被重放到还原出来的库上，正是要修的 bug。
	for _, tc := range []struct {
		suffix string
		stale  []byte
	}{
		{"-wal", staleWAL},
		{"-shm", staleSHM},
	} {
		got, err := os.ReadFile(dbPath + tc.suffix)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", dbPath+tc.suffix, err)
		}
		if bytes.Contains(got, tc.stale) {
			t.Fatalf("stale %s content survived swap", tc.suffix)
		}
	}
}

// TestSwapDatabase_DeletesSidecarsBeforeRename 钉住删除与 rename 的先后：
// 还原源不存在，rename 必失败，但删除必须已经发生。顺序反了（先 rename 再
// 删）就会在崩溃/失败时留下"新主库 + 旧 WAL"的组合，下次打开即重放旧 WAL。
//
// 注意不能用"内容非法的还原源"来触发失败：SQLite 打开非法主库时会顺手
// 清掉旁边的 -wal/-shm，那样在旧实现里也能通过，测不出东西。
func TestSwapDatabase_DeletesSidecarsBeforeRename(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "app.db")
	sqliteMgr := storage.NewSqliteManager().Init(dbPath)
	if err := sqliteMgr.Open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = sqliteMgr.Close() })

	mgr, err := NewLocal(sqliteMgr, dbPath, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("new backup manager: %v", err)
	}

	for _, suf := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(dbPath+suf, []byte("stale sidecar"), 0o600); err != nil {
			t.Fatalf("write stale %s: %v", suf, err)
		}
	}

	missing := filepath.Join(dir, "does-not-exist.db")
	err = mgr.swapDatabase(missing)
	if !errors.Is(err, ErrRestoreFailed) {
		t.Fatalf("swapDatabase with missing src: got %v, want ErrRestoreFailed", err)
	}
	for _, suf := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dbPath + suf); !os.IsNotExist(err) {
			t.Fatalf("stale %s still present after failed swap (stat err=%v)", suf, err)
		}
	}
}
