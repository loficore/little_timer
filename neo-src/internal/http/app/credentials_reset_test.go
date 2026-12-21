// credentials_reset_test.go —— App.ResetCredentials 的行为测试。
//
// 重置是破坏性操作，且是安卓上唯一能摆脱"主密钥不在托管中"的出口
// （安卓的 Wails 客户端此前直接抛 unsupported，用户无路可走）。因此这里
// 钉住三件事：真删 key、真建新 key、真清盘；失败时返回的哨兵可被调用方
// 映射成稳定文案；降级态（盘上有 blob、key 不在）也能重置成功。
package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"little-timer/internal/crypto"
	"little-timer/internal/domain"
	"little-timer/internal/keystore"
	"little-timer/internal/keystore/keystoretest"
	"little-timer/internal/settings"
	"little-timer/internal/storage"
)

// countingKeystore 在内存 fake 外面套一层计数与失败注入。
// 它按真实后端语义建模：DeleteMasterKey 之后 key 不存在，EnsureMasterKey
// 之后 key 存在（keystoretest.FakeKeystore 的 hasKey 是构造期开关）。
type countingKeystore struct {
	keystoretest.FakeKeystore
	deleted   int
	ensured   int
	deleteErr error
	ensureErr error
}

var _ keystore.Keystore = (*countingKeystore)(nil)

func (c *countingKeystore) DeleteMasterKey() error {
	c.deleted++
	if c.deleteErr != nil {
		return c.deleteErr
	}
	c.FakeKeystore = keystoretest.New(c.FakeKeystore.Name(), false)
	return nil
}

func (c *countingKeystore) EnsureMasterKey() error {
	c.ensured++
	if c.ensureErr != nil {
		return c.ensureErr
	}
	c.FakeKeystore = keystoretest.New(c.FakeKeystore.Name(), true)
	return nil
}

func newCountingKeystore(hasKey bool) *countingKeystore {
	return &countingKeystore{FakeKeystore: keystoretest.New("secret-service", hasKey)}
}

// TestApp_ResetCredentials_ClearsEverything 正常态重置：删 key、建新 key、
// 清空凭据存储、清掉 settings 侧凭据标记，并且之后能重新写入。
func TestApp_ResetCredentials_ClearsEverything(t *testing.T) {
	ks := newCountingKeystore(true)
	a := newSecretTestApp(t, ks)

	if err := a.Secrets().Store([]byte("llm_api_key"), []byte("sk-1")); err != nil {
		t.Fatalf("Store: %v", err)
	}
	// 预置 settings 侧的凭据标记（"有 WebDAV 密码"）——走真实写路径，不裸改 DB。
	if err := a.Settings.UpdateBackupConfigFromJSON(
		`{"target_type":"webdav","webdav_username":"u","webdav_password":"p"}`); err != nil {
		t.Fatalf("seed webdav creds: %v", err)
	}
	var hasBefore int
	if err := a.SQLite.DB().QueryRow(
		`SELECT has_webdav_password FROM backup_config WHERE id = 1;`).Scan(&hasBefore); err != nil {
		t.Fatalf("读初始凭据标记: %v", err)
	}
	if hasBefore != 1 {
		t.Fatalf("前提不成立：has_webdav_password = %d, want 1", hasBefore)
	}
	secretPath := secretStorePath(a.DBPath)
	if _, err := os.Stat(secretPath); err != nil {
		t.Fatalf("前提不成立：store 后应有 secret.db: %v", err)
	}
	ensuredBefore := ks.ensured

	if err := a.ResetCredentials(); err != nil {
		t.Fatalf("ResetCredentials: %v", err)
	}

	if ks.deleted != 1 {
		t.Errorf("DeleteMasterKey 调用次数 = %d, want 1", ks.deleted)
	}
	if got := ks.ensured - ensuredBefore; got < 1 {
		t.Errorf("重置期间 EnsureMasterKey 调用次数 = %d, want ≥1（删 key 后必须重建）", got)
	}
	if ok, err := ks.HasMasterKey(); err != nil || !ok {
		t.Errorf("重置后 HasMasterKey = %v, %v; want true（必须有一把新 key）", ok, err)
	}
	if lf := a.Secrets().LoadFailure(); lf != nil {
		t.Errorf("重置后 LoadFailure() = %v, want nil", lf)
	}
	items, err := a.Secrets().Items()
	if err != nil || len(items) != 0 {
		t.Errorf("重置后 Items() = %v, %v; want 空", items, err)
	}
	// 重开一个从磁盘加载的实例：证明清掉的是磁盘内容，而不是只清了内存 cache。
	// （正常态走 Clear()，磁盘上留的是空 envelope，不是删文件。）
	fresh := crypto.NewSecretStorage(secretPath, ks)
	if _, err := fresh.Retrieve([]byte("llm_api_key")); !errors.Is(err, crypto.ErrSecretNotFound) {
		t.Errorf("重置后重开实例 Retrieve = %v, want ErrSecretNotFound", err)
	}
	var hasWebdav int
	if err := a.SQLite.DB().QueryRow(
		`SELECT has_webdav_password FROM backup_config WHERE id = 1;`).Scan(&hasWebdav); err != nil {
		t.Fatalf("读凭据标记: %v", err)
	}
	if hasWebdav != 0 {
		t.Errorf("has_webdav_password = %d, want 0（重置后不得仍声称有凭据）", hasWebdav)
	}
	// 新 key 链路必须通：重置之后能重新写入。
	if err := a.Secrets().Store([]byte("llm_api_key"), []byte("sk-2")); err != nil {
		t.Fatalf("重置后 Store: %v", err)
	}
}

// newResetTestApp 在指定 dbPath 上建 App（secret.db 与 db 同级），
// 便于两个 App 共享同一份磁盘 blob（模拟"重启后 key 不在了"）。
func newResetTestApp(t *testing.T, dbPath string, ks keystore.Keystore) *App {
	t.Helper()
	sqlite := storage.NewSqliteManager().Init(dbPath)
	if err := sqlite.Open(); err != nil {
		t.Fatalf("sqlite open: %v", err)
	}
	t.Cleanup(func() { _ = sqlite.Close() })
	if err := sqlite.Migrate(); err != nil {
		t.Fatalf("sqlite migrate: %v", err)
	}
	sm, err := settings.NewFromSqliteManager(sqlite, dbPath)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	a := NewApp(domain.NewClockManager(domain.NewDefaultClockTaskConfig()), sm, sqlite, nil, dbPath)
	a.Keystore = ks
	return a
}

// TestApp_ResetCredentials_FromDegradedState 覆盖安卓用户的真实状态：
// 盘上有 secret.db、硬件 key 不在托管里（降级态）。重置必须仍然成功
// （这是唯一的逃生通道），并且清盘后能重新写入。
func TestApp_ResetCredentials_FromDegradedState(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")

	// 先用正常 keystore 造出盘上的 blob。
	writer := newCountingKeystore(true)
	a1 := newResetTestApp(t, dbPath, writer)
	if err := a1.Secrets().Store([]byte("llm_api_key"), []byte("sk-old")); err != nil {
		t.Fatalf("Store: %v", err)
	}
	secretPath := secretStorePath(dbPath)
	if _, err := os.Stat(secretPath); err != nil {
		t.Fatalf("前提不成立：store 后应有 secret.db: %v", err)
	}

	// 换一个没有 key 的 keystore 重建 App（绕过 Secrets() 的 sync.Once），
	// 复现"盘上有 blob、key 不在托管中"的降级态。
	broken := newCountingKeystore(false)
	a2 := newResetTestApp(t, dbPath, broken)
	if lf := a2.Secrets().LoadFailure(); lf == nil {
		t.Fatal("前提不成立：降级态应有 LoadFailure")
	}

	if err := a2.ResetCredentials(); err != nil {
		t.Fatalf("降级态 ResetCredentials: %v", err)
	}
	if _, err := os.Stat(secretPath); !os.IsNotExist(err) {
		t.Errorf("降级态重置后 secret.db 仍在（err=%v）", err)
	}
	if broken.ensured != 1 {
		t.Errorf("降级态重置必须建一把新 key，EnsureMasterKey 调用次数 = %d, want 1", broken.ensured)
	}
	if err := a2.Secrets().Store([]byte("llm_api_key"), []byte("sk-new")); err != nil {
		t.Fatalf("重置后 Store: %v", err)
	}
}

// TestApp_ResetCredentials_ErrorMapping 失败必须映射到稳定哨兵，
// 供 HTTP handler / Wails 绑定产出稳定文案（不泄露内部原因）。
func TestApp_ResetCredentials_ErrorMapping(t *testing.T) {
	ks := newCountingKeystore(true)
	ks.deleteErr = errors.New("boom")
	a := newSecretTestApp(t, ks)
	if err := a.ResetCredentials(); !errors.Is(err, ErrResetDeleteKey) {
		t.Fatalf("删除 key 失败 → %v, want ErrResetDeleteKey", err)
	}

	ks2 := newCountingKeystore(true)
	ks2.ensureErr = errors.New("boom")
	a2 := newSecretTestApp(t, ks2)
	if err := a2.ResetCredentials(); !errors.Is(err, ErrResetEnsureKey) {
		t.Fatalf("建 key 失败 → %v, want ErrResetEnsureKey", err)
	}
}

// TestWailsBackupService_ResetCredentials 覆盖安卓入口：Wails 绑定的方法
// 必须真的清掉凭据，而不是返回一个"成功"的空壳（安卓此前没有这个出口）。
func TestWailsBackupService_ResetCredentials(t *testing.T) {
	ks := newCountingKeystore(true)
	a := newSecretTestApp(t, ks)
	if err := a.Secrets().Store([]byte("llm_api_key"), []byte("sk-wails")); err != nil {
		t.Fatalf("Store: %v", err)
	}

	svc := NewBackupService(a)
	res, err := svc.ResetCredentials()
	if err != nil {
		t.Fatalf("ResetCredentials: %v", err)
	}
	m, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("返回值类型 = %T, want map[string]any", res)
	}
	if m["success"] != true {
		t.Errorf("success = %v, want true", m["success"])
	}
	if ks.deleted != 1 {
		t.Errorf("DeleteMasterKey 调用次数 = %d, want 1", ks.deleted)
	}
	items, err := a.Secrets().Items()
	if err != nil || len(items) != 0 {
		t.Errorf("重置后 Items() = %v, %v; want 空", items, err)
	}
}

// TestWailsBackupService_ResetCredentials_SurfacesError 失败必须回传可读错误，
// 且不含任何凭据内容。
func TestWailsBackupService_ResetCredentials_SurfacesError(t *testing.T) {
	ks := newCountingKeystore(true)
	ks.deleteErr = errors.New("boom")
	a := newSecretTestApp(t, ks)

	_, err := NewBackupService(a).ResetCredentials()
	if err == nil {
		t.Fatal("ResetCredentials 失败时必须返回 error")
	}
	if !errors.Is(err, ErrResetDeleteKey) {
		t.Errorf("err = %v, want 可链到 ErrResetDeleteKey", err)
	}
}
