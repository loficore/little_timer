package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"little-timer/internal/crypto"
	"little-timer/internal/domain"
	"little-timer/internal/http/app"
	"little-timer/internal/keystore"
	"little-timer/internal/keystore/keystoretest"
	"little-timer/internal/settings"
	"little-timer/internal/storage"
	"little-timer/internal/storage/backup"
)

// setupCredentialsRouter 注册 credentials 两条路由（与生产 router 对齐的最小
// 引擎）。路由注册本身的断言在 internal/http 包（那里能用 NewRouter）；
// 本文件只验 handler 行为。
func setupCredentialsRouter(t *testing.T, a *app.App) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("app", a)
		c.Next()
	})
	r.GET("/api/credentials/status", CredentialsStatus)
	r.POST("/api/credentials/reset", CredentialsReset)
	r.POST("/api/credentials/unlock", CredentialsUnlock)
	return r
}

// newCredentialsTestApp 构造带真 SQLite + settings + 内存 keystore 的 App。
// hasKey 控制 keystore 是否视 master key 为存在，用于造"磁盘有 blob 但 key
// 不在托管中"的降级态。
func newCredentialsTestApp(t *testing.T, hasKey bool) (*app.App, string) {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")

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
	bm, err := backup.NewLocal(sqlite, dbPath, filepath.Join(tmpDir, "backups"))
	if err != nil {
		t.Fatalf("backup manager: %v", err)
	}
	a := app.NewApp(domain.NewClockManager(domain.NewDefaultClockTaskConfig()), sm, sqlite, bm, dbPath)
	a.Keystore = keystoretest.New("secret-service", hasKey)
	_ = a.Secrets()
	return a, tmpDir
}

// openRawDB 开一条独立的只读连接，用于断言 SQLite 里的标记列
// （SettingsManager 没有暴露 DB，那属于生产 API 面，不为测试开口子）。
func openRawDB(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// ---- status ----

// TestCredentialsStatus_Normal 正常态：backend 取 keystore 的 Name()。
func TestCredentialsStatus_Normal(t *testing.T) {
	a, _ := newCredentialsTestApp(t, true)
	w := doJSON(t, setupCredentialsRouter(t, a), http.MethodGet, "/api/credentials/status", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", w.Code)
	}
	var st domain.CredentialStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("响应不是 CredentialStatus JSON: %v", err)
	}
	if st.Backend != "secret-service" {
		t.Errorf("backend = %q, want secret-service", st.Backend)
	}
	if st.HasSecret {
		t.Error("has_secret = true，尚未存入任何凭据")
	}
}

// TestCredentialsStatus_HasSecret 存过凭据后 has_secret 反映为 true。
func TestCredentialsStatus_HasSecret(t *testing.T) {
	a, _ := newCredentialsTestApp(t, true)
	if err := a.Secrets().Store([]byte("llm_api_key"), []byte("sk-x")); err != nil {
		t.Fatalf("store: %v", err)
	}
	w := doJSON(t, setupCredentialsRouter(t, a), http.MethodGet, "/api/credentials/status", nil)
	var st domain.CredentialStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !st.HasSecret {
		t.Error("has_secret = false，store 里明明有条目")
	}
}

// TestCredentialsStatus_BrokenPairReportsUnavailable 覆盖 Review Focus #2：
// keystore item 被用户删除 / keyring 被重置，而磁盘上的 secret.db 还在。
// 此时**不得**静默报成"没有凭据"——那会让前端引导用户重新填写，掩盖掉真正的
// 环境问题。必须 backend=unavailable 且 detail 非空。
func TestCredentialsStatus_BrokenPairReportsUnavailable(t *testing.T) {
	a, tmpDir := newCredentialsTestApp(t, true)
	// 先在正常态写入凭据，留下磁盘 blob。
	if err := a.Secrets().Store([]byte("llm_api_key"), []byte("sk-x")); err != nil {
		t.Fatalf("store: %v", err)
	}
	secretPath := filepath.Join(tmpDir, "secret.db")
	if _, err := os.Stat(secretPath); err != nil {
		t.Fatalf("前提不成立：store 后应有 secret.db: %v", err)
	}

	// 模拟 keyring 被重置：master key 不在了，磁盘 secret.db 仍在。
	// 换 App 重建以绕过 Secrets() 的 sync.Once（单 App 生命周期内不可重注入）。
	a2 := app.NewApp(a.Clock, a.Settings, a.SQLite, a.Backup, a.DBPath)
	a2.Keystore = keystoretest.New("secret-service", false)
	_ = a2.Secrets()

	w := doJSON(t, setupCredentialsRouter(t, a2), http.MethodGet, "/api/credentials/status", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200（降级态也返 200）", w.Code)
	}
	var st domain.CredentialStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if st.Backend != "unavailable" {
		t.Errorf("backend = %q, want unavailable", st.Backend)
	}
	if st.Detail == "" {
		t.Error("detail 为空：不可用必须给出可操作原因")
	}
	if st.Reason != "keystore" {
		t.Errorf("reason = %q, want keystore（密钥环侧失败，应走「检查密钥服务」文案）", st.Reason)
	}
	if !st.HasSecret {
		t.Error("has_secret = false，磁盘上确实还有 secret.db，应反映存在")
	}
}

// TestCredentialsStatus_LegacyFileReportsFormatReason 覆盖 v1 遗留 / 未加密的
// secret.db：master key 完好托管在密钥环里，失败原因是磁盘内容不是 v2 envelope。
// 此时「系统密钥服务不可用」是误诊——把它归到 keystore 会引导升级用户去装
// gnome-keyring / 查 KWallet，而唯一出路是重置凭据。
func TestCredentialsStatus_LegacyFileReportsFormatReason(t *testing.T) {
	a, tmpDir := newCredentialsTestApp(t, true)
	secretPath := filepath.Join(tmpDir, "secret.db")
	if err := os.WriteFile(secretPath, []byte("LTMSECv1legacy-blob"), 0o600); err != nil {
		t.Fatalf("写入 v1 遗留 blob: %v", err)
	}

	// 换 App 重建以绕过 Secrets() 的 sync.Once，让构造流程读到盘上的 v1 文件。
	a2 := app.NewApp(a.Clock, a.Settings, a.SQLite, a.Backup, a.DBPath)
	a2.Keystore = keystoretest.New("secret-service", true)
	_ = a2.Secrets()
	if lf := a2.Secrets().LoadFailure(); lf == nil {
		t.Fatal("前提不成立：期望 v1 文件进入载入失败态，LoadFailure() 却为 nil")
	}

	w := doJSON(t, setupCredentialsRouter(t, a2), http.MethodGet, "/api/credentials/status", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200（降级态也返 200）", w.Code)
	}
	var st domain.CredentialStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if st.Backend != "unavailable" {
		t.Errorf("backend = %q, want unavailable", st.Backend)
	}
	if st.Reason != "format" {
		t.Errorf("reason = %q, want format（成因是文件格式，不是密钥服务）", st.Reason)
	}
	if !st.HasSecret {
		t.Error("has_secret = false，盘上确实有 secret.db，应反映存在")
	}
}

// ---- reset ----

// TestCredentialsReset_ClearsSecretsAndFlags reset 必须真把凭据抹干净：
// secret store 空了、settings 的 has_* 归 0。否则重置后配置仍声称"有凭据"，
// 下次保存会把凭据写进一把与旧数据无关的 store。
func TestCredentialsReset_ClearsSecretsAndFlags(t *testing.T) {
	a, tmpDir := newCredentialsTestApp(t, true)
	if err := a.Secrets().Store([]byte("llm_api_key"), []byte("sk-x")); err != nil {
		t.Fatalf("store: %v", err)
	}
	// 预置 has_webdav_password=1（走真实写路径，不裸改 DB）。
	if err := a.Settings.UpdateBackupConfigFromJSON(
		`{"target_type":"webdav","webdav_username":"u","webdav_password":"p"}`); err != nil {
		t.Fatalf("seed webdav creds: %v", err)
	}
	raw := openRawDB(t, a.DBPath)
	var has int
	if err := raw.QueryRow(`SELECT has_webdav_password FROM backup_config WHERE id = 1;`).Scan(&has); err != nil {
		t.Fatalf("读 has_webdav_password: %v", err)
	}
	if has != 1 {
		t.Fatalf("前提不成立：has_webdav_password = %d, want 1", has)
	}

	w := doJSON(t, setupCredentialsRouter(t, a), http.MethodPost, "/api/credentials/reset", nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("code = %d, want 204; body=%s", w.Code, w.Body.String())
	}

	// 重开 store 读磁盘，不复用可能已被污染的 cache。
	fresh := crypto.NewSecretStorage(filepath.Join(tmpDir, "secret.db"), a.Keystore)
	_, err := fresh.Retrieve([]byte("llm_api_key"))
	if !errors.Is(err, crypto.ErrSecretNotFound) {
		t.Errorf("Retrieve err = %v，want ErrSecretNotFound（重置后确实不该有）", err)
	}

	if err := raw.QueryRow(`SELECT has_webdav_password FROM backup_config WHERE id = 1;`).Scan(&has); err != nil {
		t.Fatalf("重读 has_webdav_password: %v", err)
	}
	if has != 0 {
		t.Errorf("has_webdav_password = %d, want 0（重置后必须清标记）", has)
	}
}

// TestCredentialsReset_WithLoadFailurePurgesFile 覆盖 Review Focus #1：
// secret.db 拷自另一台机器/账户（master key 不在托管中而磁盘 blob 仍在）
// 的损坏对状态下，reset 原先返回 500，用户被永久锁死。现在必须走 Reset
// 逃生通道返回 **204**，且 secret.db 被物理清盘、store 回到干净态。
func TestCredentialsReset_WithLoadFailurePurgesFile(t *testing.T) {
	a, tmpDir := newCredentialsTestApp(t, true)
	if err := a.Secrets().Store([]byte("llm_api_key"), []byte("sk-x")); err != nil {
		t.Fatalf("store: %v", err)
	}
	secretPath := filepath.Join(tmpDir, "secret.db")
	if _, err := os.Stat(secretPath); err != nil {
		t.Fatalf("前提不成立：store 后应有 secret.db: %v", err)
	}

	// 构造损坏对：master key 不托管（hasKey=false）但磁盘 blob 仍在。
	// 换 App 重建以绕过 Secrets() 的 sync.Once（与 status 侧同款手法）。
	a2 := app.NewApp(a.Clock, a.Settings, a.SQLite, a.Backup, a.DBPath)
	a2.Keystore = keystoretest.New("secret-service", false)
	_ = a2.Secrets()
	if lf := a2.Secrets().LoadFailure(); lf == nil {
		t.Fatal("前提不成立：期望载入失败态，LoadFailure() 却为 nil")
	}

	w := doJSON(t, setupCredentialsRouter(t, a2), http.MethodPost, "/api/credentials/reset", nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("载入失败态下 reset = %d, want 204; body=%s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(secretPath); !os.IsNotExist(err) {
		t.Errorf("reset 后 secret.db 仍在盘上: stat = %v", err)
	}
	if lf := a2.Secrets().LoadFailure(); lf != nil {
		t.Errorf("reset 后 LoadFailure() = %v, want nil（失败态已被逃生通道清除）", lf)
	}
	names, err := a2.Secrets().Items()
	if err != nil {
		t.Fatalf("reset 后 Items: %v", err)
	}
	if len(names) != 0 {
		t.Errorf("reset 后 Items = %v, want 空", names)
	}
}

// ---- locked / unlock ----

// lockedRebuild 用一把「锁定态」的 keystore 重建 App，指向同一份 DB 与
// secret.db。返回前已完成 Secrets() 构造（构造期就会因为解不开而进入
// loadFailure），复刻「重启后 KWallet 钱包还锁着」的真实状态。
func lockedRebuild(t *testing.T, a *app.App, ks keystore.Keystore) *app.App {
	t.Helper()
	a2 := app.NewApp(a.Clock, a.Settings, a.SQLite, a.Backup, a.DBPath)
	a2.Keystore = ks
	_ = a2.Secrets()
	return a2
}

// TestCredentialsStatus_LockedReportsLockedReason 密钥环锁定时：
//   - 不得报成 backend=unavailable —— 通道是好的，只是锁着；
//   - reason = "locked"、locked = true，前端才能走「解锁系统密钥环」文案；
//   - backend 仍是真实 keystore 名（secret-service）。
func TestCredentialsStatus_LockedReportsLockedReason(t *testing.T) {
	a, _ := newCredentialsTestApp(t, true)
	if err := a.Secrets().Store([]byte("webdav_password"), []byte("p")); err != nil {
		t.Fatalf("store: %v", err)
	}

	ks := keystoretest.New("secret-service", true).WithLocked(true)
	a2 := lockedRebuild(t, a, ks)
	if lf := a2.Secrets().LoadFailure(); lf == nil {
		t.Fatal("前提不成立：锁定态构造应进入载入失败态，LoadFailure() 却为 nil")
	}

	w := doJSON(t, setupCredentialsRouter(t, a2), http.MethodGet, "/api/credentials/status", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var st domain.CredentialStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("响不是 CredentialStatus JSON: %v", err)
	}
	if !st.Locked {
		t.Error("locked = false，密钥环明明处于锁定态")
	}
	if st.Reason != "locked" {
		t.Errorf("reason = %q, want locked", st.Reason)
	}
	if st.Backend != "secret-service" {
		t.Errorf("backend = %q, want secret-service（锁定不是 unavailable）", st.Backend)
	}
	if st.Detail == "" {
		t.Error("detail 为空：锁定态也要给出可读原因")
	}
	if !st.HasSecret {
		t.Error("has_secret = false，磁盘上确实还有 secret.db")
	}
}

// TestCredentialsUnlock_TriggersAndReloads 解锁接口成功路径：
// 调 Unlock → Reload 把原先钉死的 loadFailure 清掉 → 返回 locked=false，
// 且凭据重新读得出来。漏了 Reload 的话，状态会永远停在「锁定」。
func TestCredentialsUnlock_TriggersAndReloads(t *testing.T) {
	a, _ := newCredentialsTestApp(t, true)
	if err := a.Secrets().Store([]byte("webdav_password"), []byte("p")); err != nil {
		t.Fatalf("store: %v", err)
	}

	ks := keystoretest.New("secret-service", true).WithLocked(true)
	a2 := lockedRebuild(t, a, ks)

	w := doJSON(t, setupCredentialsRouter(t, a2), http.MethodPost, "/api/credentials/unlock", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var st domain.CredentialStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("响应不是 CredentialStatus JSON: %v", err)
	}
	if st.Locked {
		t.Error("locked = true，解锁后应为 false")
	}
	if st.Reason == "locked" {
		t.Errorf("reason = %q，解锁后不应再是 locked", st.Reason)
	}
	if lf := a2.Secrets().LoadFailure(); lf != nil {
		t.Errorf("解锁后 LoadFailure() = %v, want nil（Reload 没生效）", lf)
	}
	got, err := a2.Secrets().Retrieve([]byte("webdav_password"))
	if err != nil {
		t.Fatalf("解锁后 Retrieve: %v", err)
	}
	if string(got) != "p" {
		t.Errorf("Retrieve = %q, want p", got)
	}
}

// TestCredentialsUnlock_CancelledReturns409 用户关掉解锁对话框时：
// 409 + code=unlock_failed（前端按这个 code 走「解锁失败」文案）。
func TestCredentialsUnlock_CancelledReturns409(t *testing.T) {
	a, _ := newCredentialsTestApp(t, true)
	if err := a.Secrets().Store([]byte("webdav_password"), []byte("p")); err != nil {
		t.Fatalf("store: %v", err)
	}

	ks := keystoretest.New("secret-service", true).
		WithLocked(true).
		WithUnlockErr(fmt.Errorf("%w: 用户取消了系统密钥环解锁", keystore.ErrLocked))
	a2 := lockedRebuild(t, a, ks)

	w := doJSON(t, setupCredentialsRouter(t, a2), http.MethodPost, "/api/credentials/unlock", nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("code = %d, want 409; body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Success {
		t.Error("success = true，取消解锁不得报成功")
	}
	if resp.Code != "unlock_failed" {
		t.Errorf("code = %q, want unlock_failed", resp.Code)
	}
	if resp.Error == "" {
		t.Error("error 为空：失败必须给出原因")
	}
}

// failDeleteKeystore 在内存 fake 上让 DeleteMasterKey 失败，用来验证
// reset 的失败路径文案。keystoretest.FakeKeystore 的其余方法保持原语义。
type failDeleteKeystore struct {
	keystoretest.FakeKeystore
}

func (f failDeleteKeystore) DeleteMasterKey() error {
	return fmt.Errorf("%w: 模拟删除失败", keystore.ErrUnavailable)
}

// TestCredentialsReset_FailureBodyUnchanged 钉住失败响应的契约：500 +
// {"success":false,"error":"重置失败：<原因>"}。重置实现挪到 app 层之后，
// 文案由 app 层哨兵决定 —— 这里确保 HTTP 侧的拼接口径没变。
func TestCredentialsReset_FailureBodyUnchanged(t *testing.T) {
	a, _ := newCredentialsTestApp(t, true)
	a2 := app.NewApp(a.Clock, a.Settings, a.SQLite, a.Backup, a.DBPath)
	a2.Keystore = failDeleteKeystore{FakeKeystore: keystoretest.New("secret-service", true)}
	_ = a2.Secrets()

	w := doJSON(t, setupCredentialsRouter(t, a2), http.MethodPost, "/api/credentials/reset", nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("code = %d, want 500; body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Success {
		t.Error("success = true，失败路径不得报成功")
	}
	want := "重置失败：" + app.ErrResetDeleteKey.Error()
	if resp.Error != want {
		t.Errorf("error = %q, want %q", resp.Error, want)
	}
}
