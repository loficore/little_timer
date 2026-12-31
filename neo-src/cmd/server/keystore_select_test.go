// keystore_select_test.go —— 启动期 keystore 选择与 master key 文件路径推导的
// 行为测试。纯决策函数，不触碰 DB / D-Bus / 磁盘（file 后端只构造不落盘）。
package main

import (
	"path/filepath"
	"testing"

	"little-timer/internal/keystore"
)

// TestSelectKeystore_File file 后端按给定路径构造，Name() 标识为 "file"。
func TestSelectKeystore_File(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "keystore.key")
	ks, err := selectKeystore("file", keyPath)
	if err != nil {
		t.Fatalf("selectKeystore(file): %v", err)
	}
	if ks == nil {
		t.Fatal("selectKeystore(file) 返回 nil")
	}
	if ks.Name() != "file" {
		t.Errorf("Name() = %q, want file", ks.Name())
	}
}

// TestSelectKeystore_InvalidKind 未知后端必须报错，不静默回退到平台实现。
func TestSelectKeystore_InvalidKind(t *testing.T) {
	ks, err := selectKeystore("bogus", filepath.Join(t.TempDir(), "keystore.key"))
	if err == nil {
		t.Fatalf("selectKeystore(bogus) 应报错，实际返回 %v", ks)
	}
}

// TestSelectKeystore_Auto auto 跟随平台实现：平台实现已注册时返回它，
// 未注册（nil）时报错而不是静默降级。
func TestSelectKeystore_Auto(t *testing.T) {
	cur := keystore.Current()
	ks, err := selectKeystore("auto", filepath.Join(t.TempDir(), "keystore.key"))
	if cur == nil {
		if err == nil {
			t.Fatalf("平台 keystore 未注册时必须报错，实际返回 %v", ks)
		}
		return
	}
	if err != nil {
		t.Fatalf("selectKeystore(auto): %v", err)
	}
	if ks == nil || ks.Name() != cur.Name() {
		t.Errorf("auto 应返回平台后端 %q，实际 %v", cur.Name(), ks)
	}
}

// TestSelectKeystore_SecretService 只有平台后端确实是 secret-service 时才返回；
// 其它后端（或未注册）必须报错，避免静默用了别的后端。
func TestSelectKeystore_SecretService(t *testing.T) {
	cur := keystore.Current()
	ks, err := selectKeystore("secret-service", filepath.Join(t.TempDir(), "keystore.key"))
	if cur != nil && cur.Name() == "secret-service" {
		if err != nil {
			t.Fatalf("selectKeystore(secret-service): %v", err)
		}
		if ks == nil || ks.Name() != "secret-service" {
			t.Errorf("应返回 secret-service 后端，实际 %v", ks)
		}
		return
	}
	if err == nil {
		t.Fatalf("当前平台后端不是 secret-service 时必须报错，实际返回 %v", ks)
	}
}

// TestResolveKeyFilePath_Default 未传 --key-file 时 master key 文件与 DB 同目录。
func TestResolveKeyFilePath_Default(t *testing.T) {
	dbPath := filepath.Join("/var/lib/little_timer", "little_timer.db")
	got := resolveKeyFilePath(dbPath, "")
	want := filepath.Join(filepath.Dir(dbPath), "keystore.key")
	if got != want {
		t.Errorf("resolveKeyFilePath(%q, \"\") = %q, want %q", dbPath, got, want)
	}
}

// TestResolveKeyFilePath_ExplicitWins 显式 --key-file 原样生效，不被默认路径覆盖。
func TestResolveKeyFilePath_ExplicitWins(t *testing.T) {
	dbPath := filepath.Join("/var/lib/little_timer", "little_timer.db")
	const explicit = "/etc/little_timer/custom.key"
	got := resolveKeyFilePath(dbPath, explicit)
	if got != explicit {
		t.Errorf("resolveKeyFilePath(%q, %q) = %q, want %q", dbPath, explicit, got, explicit)
	}
}
