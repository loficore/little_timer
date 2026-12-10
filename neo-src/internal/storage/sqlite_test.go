package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestOpen_ForeignKeysOnEveryPooledConnection 钉住"外键对池里每一条连接都生效"。
//
// database/sql 是连接池：PRAGMA foreign_keys 只作用于执行它的那一条物理连接，
// 池后续新建的连接外键默认 OFF —— 外键约束会静默失效。所以这里同时借出
// 两条连接（第一条不归还，池才会新建第二条物理连接），各自读
// PRAGMA foreign_keys，两个值都必须是 1。
func TestOpen_ForeignKeysOnEveryPooledConnection(t *testing.T) {
	m := NewSqliteManager().Init(filepath.Join(t.TempDir(), "t.db"))
	if err := m.Open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = m.Close() }()

	ctx := context.Background()
	var conns []*sql.Conn
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()

	for i := 0; i < 2; i++ {
		conn, err := m.DB().Conn(ctx)
		if err != nil {
			t.Fatalf("conn: %v", err)
		}
		conns = append(conns, conn)

		var fk int
		if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
			t.Fatalf("pragma: %v", err)
		}
		if fk != 1 {
			t.Fatalf("conn %d: foreign_keys = %d, want 1", i, fk)
		}
	}
}

// TestOpen_JournalModeIsWAL 确认 DSN 里的 _journal_mode=WAL 真的落到
// 文件上（journal_mode 是数据库文件的持久属性，不是连接级 PRAGMA）。
func TestOpen_JournalModeIsWAL(t *testing.T) {
	m := NewSqliteManager().Init(filepath.Join(t.TempDir(), "t.db"))
	if err := m.Open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = m.Close() }()

	var mode string
	if err := m.DB().QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("pragma journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want %q", mode, "wal")
	}
}

// TestOpen_PathWithQueryAndFragmentChars 确认路径里含 ? / # / % 时 DSN 仍能
// 打开正确的文件。DSN 是 URI 形态：未转义的 ? 会被 mattn 当成参数分隔符、
// # 会被 SQLite 当成 fragment 起点、% 会被当成转义引导符，三种情况都会
// 指到错误的文件（甚至悄悄建出一个新库）。
func TestOpen_PathWithQueryAndFragmentChars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("? is not a legal filename character on Windows")
	}
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "we?ird#name%20.db")

	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = m.Close() }()

	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("expected db file at exactly %q: %v", dbPath, err)
	}
	var one int
	if err := m.DB().QueryRow("SELECT 1").Scan(&one); err != nil {
		t.Fatalf("query: %v", err)
	}
	if one != 1 {
		t.Errorf("SELECT 1 = %d, want 1", one)
	}
}
