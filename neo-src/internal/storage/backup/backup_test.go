package backup

// swapDatabase 的还原安全测试。
//
// 还原是"整库替换"：关连接 → 删旧 WAL sidecar → rename 覆盖主库 → 重开。
// WAL 模式下主库旁边有 -wal / -shm 两个 sidecar；旧 sidecar 若不删，下次
// 打开会被重放到还原出来的库上（异常退出或还有连接没关时会留下它们）。
//
// 注意：断言不是"文件绝对不存在"——重开连接时 SQLite 可能立刻重建
// -wal/-shm；真正要守住的是"旧 sidecar 的内容/身份没有被沿用"。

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

// TestSwapDatabase_RemovesStaleWALSidecars 用"残留的假 -wal/-shm"确定性地
// 触发旧实现的问题（不依赖真实 WAL 时序）。
func TestSwapDatabase_RemovesStaleWALSidecars(t *testing.T) {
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
