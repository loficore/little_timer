// Package app 承载 App 结构体——应用的依赖与运行时状态束。
// 每个处理器通过 Gin 上下文的 `MustGet("app")` 槽位收到 `*App`，
// 因此处理器无需导入包级全局变量即可访问时钟、设置、SQLite 管理器、
// 备份管理器和主密码状态。
//
// 将 `App` 拆到独立子包打破了本会形成的导入环
// （router → handlers → http）。router 与 handlers 都导入本包。
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"little-timer/internal/crypto"
	"little-timer/internal/domain"
	"little-timer/internal/habits"
	"little-timer/internal/keystore"
	"little-timer/internal/log"
	"little-timer/internal/settings"
	"little-timer/internal/storage"
	"little-timer/internal/storage/backup"
	"little-timer/internal/timer"
	"little-timer/internal/vault"
)

// App 汇集 HTTP 处理器所需的应用依赖与运行时状态。
//
// 每个服务器进程对应一个 App，由调用方构造（目前是
// `cmd/server/main.go` 中的服务器引导流程），再传给 `NewRouter`。
//
// `Backup` 可选——为 nil 时备份 endpoint 返回类 503 响应
// （处理器将 nil 视为"未配置备份"）。这让 http 层不依赖备份管理器是否已接线。
type App struct {
	mu sync.RWMutex

	// Clock 管理当前计时状态。
	Clock *domain.ClockManager
	// Settings 管理应用设置。
	Settings *settings.SettingsManager
	// SQLite 管理 SQLite 连接与存储子模块。
	SQLite *storage.SqliteManager
	// Backup 管理备份操作；未配置时可为 nil。
	Backup *backup.BackupManager

	// DBPath 是数据库文件路径，构造时捕获，供备份处理器使用。
	DBPath string

	// Keystore 是注入的 master key 托管(供 Secrets()/CredentialStatus 惰性
	// 建 store 时使用)。为 nil 时 ensureSecrets 回退到 keystore.Current(),
	// 便于测试替换、同时不让生产引导路径遗漏接线;启动期 fail-fast 校验由
	// Task 6 落地。
	Keystore keystore.Keystore

	// CurrentHabitID 是当前计时关联的习惯 ID。
	CurrentHabitID *int64
	// CurrentTimerSessionID 是当前计时会话 ID。
	CurrentTimerSessionID *int64

	// Habits 是 habit 域的用例层；Phase 1 转发到 storage，Phase 2 起
	// 接管 name 校验、唯一性、默认值、日期默认、进度计算。
	Habits *habits.Operations
	// Vault 是凭据 + 备份域的用例层。去锁化后（issue #13）它只保留备份用例，
	// 凭据本身由 secrets（平台 keystore 托管）持有，Vault 经 runtime.Secrets()
	// 访问，不再自己构造 SecretStorage。
	Vault *vault.Operations

	// secrets 是进程内凭据存储，由 secretsOnce 惰性创建，因此调用方构造时
	// 可以省略它。每个 App 持有自己的 Once：新建 App 会重新解析 keystore。
	secretsOnce sync.Once
	secrets     *crypto.SecretStorage

	// Timer 持有计时用例规则；App 只提供 Runtime（时钟、存储、时区与
	// session/habit 指针），不再承载计时分支。
	Timer *timer.Operations
}

// NewApp 使用给定的依赖与默认内存状态构造一个 App。
// 捕获 `dbPath` 是为了让需要磁盘路径的处理器（目前只有临时构建适配器的
// 备份处理器）能直接读取，不必从 SQLite 管理器重新推导。
func NewApp(
	clk *domain.ClockManager,
	sm *settings.SettingsManager,
	sqlite *storage.SqliteManager,
	bm *backup.BackupManager,
	dbPath string,
) *App {
	a := &App{
		Clock:    clk,
		Settings: sm,
		SQLite:   sqlite,
		Backup:   bm,
		DBPath:   dbPath,
	}
	// Phase 1 scaffold（见 .omo/plans/habit-vault-extraction.md）：
	// 构造 habits / vault 用例层。Adapter 当前不调用它们——仅 wire 好，
	// 让 Phase 2/3 迁移时只动规则、不动接线。
	if sqlite != nil {
		a.Habits = habits.New(sqlite, sm)
	}
	if sm != nil {
		a.Vault = vault.New(sm, a)
	}
	a.Timer = timer.New(a)
	return a
}

// mutex 便捷访问器——以 Lock/Unlock 形式暴露而非藏进辅助方法，
// 让处理器的加锁保持显式。

// Lock 获取 App 的写锁。
func (a *App) Lock() { a.mu.Lock() }

// Unlock 释放 App 的写锁。
func (a *App) Unlock() { a.mu.Unlock() }

// RLock 获取 App 的读锁，供 SSE 等只读消费者使用。
func (a *App) RLock() { a.mu.RLock() }

// RUnlock 释放 App 的读锁。
func (a *App) RUnlock() { a.mu.RUnlock() }

// 计时运行时访问器——满足 timer.Runtime。这些方法只读写内存字段/现有
// 依赖，不加锁；timer.Operations 的调用方已经持有 App 锁。

// ClockManager 返回时钟管理器。
func (a *App) ClockManager() *domain.ClockManager { return a.Clock }

// TimerStore 返回 timer_sessions / sessions 的存储实现。
func (a *App) TimerStore() timer.Store { return a.SQLite.Timers() }

// TimezoneOffset 返回用户相对 UTC 的时区偏移（小时）。
func (a *App) TimezoneOffset() int8 { return a.Settings.Config().Basic.Timezone }

// SessionID 返回当前计时 session 指针（可能为 nil）。
func (a *App) SessionID() *int64 { return a.CurrentTimerSessionID }

// SetSessionID 替换当前计时 session 指针。
func (a *App) SetSessionID(id *int64) { a.CurrentTimerSessionID = id }

// HabitID 返回当前计时关联的 habit 指针（可能为 nil）。
func (a *App) HabitID() *int64 { return a.CurrentHabitID }

// SetHabitID 替换当前计时关联的 habit 指针。
func (a *App) SetHabitID(id *int64) { a.CurrentHabitID = id }

// Backup 管理器访问器。持久化的 BackupConfig 一变（切换 target、轮换
// 凭据）就重建管理器——BackupManager 上没有 SetTarget 可变方法。
// 处理器和 Wails 服务通过 BackupManager()（RLock 快照）读取当前管理器，
// 配置变更时调用 Rebuild（写锁）。

// Manager 返回当前 BackupManager 快照。未配置备份时可能为 nil
// （处理器将 nil 视为"未配置备份"）。满足 vault.BackupRuntime。
func (a *App) Manager() *backup.BackupManager {
	a.RLock()
	defer a.RUnlock()
	return a.Backup
}

// Rebuild 从持久化的 BackupConfig 重建 BackupManager，并在 App 写锁保护下
// 换入。满足 vault.BackupRuntime。云端 target（webdav/s3）构建失败时，本进程
// 禁用备份:记录带 target 类型的错误日志、将 a.Backup 置 nil 并返回错误——
// 绝不静默回退到 local，因为 UI/设置宣传的是云端 target，本地备份会偏离
// 配置的行为。仅 local target 构建失败时，记录日志并回退到以默认备份目录
// 为根的 local 适配器;只有该回退也失败时才将 a.Backup 置 nil（本进程禁用备份）。
func (a *App) Rebuild(ctx context.Context) error {
	backupDir := defaultBackupDir(a.DBPath)
	cfg := a.Settings.BackupConfig()
	mgr, err := backup.NewFromConfig(ctx, a.SQLite, a.DBPath, backupDir, cfg)
	if err != nil {
		if cfg.TargetType == domain.BackupTargetWebDAV || cfg.TargetType == domain.BackupTargetS3 {
			log.Error("Rebuild: NewFromConfig failed for cloud target, disabling backup", "target_type", cfg.TargetType.String(), "error", err.Error())
			a.Lock()
			a.Backup = nil
			a.Unlock()
			return err
		}
		log.Error("Rebuild: NewFromConfig failed, falling back to local", "error", err.Error())
		mgr, err = backup.NewLocal(a.SQLite, a.DBPath, backupDir)
		if err != nil {
			log.Error("Rebuild: NewLocal fallback failed, disabling backup", "error", err.Error())
			a.Lock()
			a.Backup = nil
			a.Unlock()
			return err
		}
	}
	a.Lock()
	a.Backup = mgr
	a.Unlock()
	log.Info("Rebuild: ok", "target_type", cfg.TargetType.String())
	return nil
}

// defaultBackupDir 返回与 DB 同级的备份目录。裸文件名 DB 路径
// （Dir 为 "" 或 "."）解析为 `./backups`。
func defaultBackupDir(dbPath string) string {
	dir := filepath.Dir(dbPath)
	if dir == "" || dir == "." {
		return "backups"
	}
	return filepath.Join(dir, "backups")
}

// 凭据辅助方法。SecretStorage 由平台 keystore 托管 master key,不再有
// 主口令 / 锁的概念;SettingsManager 的 WebDAV/S3 凭据分流依赖这里的接线。

// secretStorePath 返回与 DB 同级的 secret blob 路径。裸文件名 DB 路径
// （Dir 为 "" 或 "."）解析为当前目录下的 secret.db。
func secretStorePath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "secret.db")
}

// secretFileExists 报告磁盘上是否已存在 secret blob（用于区分"新装"与
// "有历史凭据但读不出来"）。
func secretFileExists(dbPath string) bool {
	_, err := os.Stat(secretStorePath(dbPath))
	return err == nil
}

// ensureSecrets 惰性构造 SecretStorage，并把同一个实例接线到 SettingsManager
// （后者据此把 WebDAV/S3 凭据分流到 keystore Secrets，见 Task 4）。keystore
// 取自 a.Keystore，未注入时回退 keystore.Current()。构造由 sync.Once 保护：
// 并发首调只建一次、只接线一次，且 happens-before 保证后续读 a.secrets 无竞争。
func (a *App) ensureSecrets() *crypto.SecretStorage {
	a.secretsOnce.Do(func() {
		ks := a.Keystore
		if ks == nil {
			ks = keystore.Current()
		}
		a.secrets = crypto.NewSecretStorage(secretStorePath(a.DBPath), ks)
		if a.Settings != nil {
			a.Settings.SetSecretStore(a.secrets)
		}
	})
	return a.secrets
}

// Secrets 返回 SecretStorage（惰性初始化 + 接线 settings）。供需要存 / 取受
// keystore 保护的 secret 的调用方使用（例如 LLM API Key、备份凭据）。
func (a *App) Secrets() *crypto.SecretStorage {
	return a.ensureSecrets()
}

// ActiveKeystore 返回当前生效的 keystore：注入优先，否则回退平台实现。
// 导出是因为跨包消费——handlers 的 credentials 端点要拿它做 reset。
func (a *App) ActiveKeystore() keystore.Keystore {
	if a.Keystore != nil {
		return a.Keystore
	}
	return keystore.Current()
}

// CredentialStatus 概览凭据子系统健康度。载入失败态（磁盘有 blob 但 master
// key 缺失 / 解封失败）透出 Backend="unavailable" + 非空 Detail，绝不假装
// "没有凭据"；否则取生效 keystore 的 Name()，HasSecret 反映 store 内是否
// 已有 secret。Detail / 日志只带错误文本，绝不含凭据值。
func (a *App) CredentialStatus() domain.CredentialStatus {
	ks := a.ActiveKeystore()
	locked := keystoreLocked(ks)
	store := a.ensureSecrets()
	if lf := store.LoadFailure(); lf != nil {
		// 锁定时解封失败是**预期**结果,不是环境坏了:报 locked 而不是
		// unavailable,UI 才能把"去解锁系统密钥环"和"去修密钥服务"分开。
		if locked && ks != nil {
			return domain.CredentialStatus{
				Backend:   ks.Name(),
				Reason:    "locked",
				Detail:    keyringLockedDetail,
				HasSecret: secretFileExists(a.DBPath),
				Locked:    true,
			}
		}
		return domain.CredentialStatus{
			Backend:   "unavailable",
			Reason:    loadFailureReason(lf),
			Detail:    lf.Error(),
			HasSecret: secretFileExists(a.DBPath),
		}
	}
	backend := "unavailable"
	reason := "keystore"
	detail := ""
	if ks != nil {
		backend = ks.Name()
		reason = ""
	} else {
		// 维持 "unavailable ⇒ Detail 非空" 不变式:平台 keystore 缺失时
		// 也要透出原因,绝不留下空的不可用说明。
		detail = "平台 keystore 未注册"
	}
	if locked && reason == "" {
		reason = "locked"
		detail = keyringLockedDetail
	}
	items, err := store.Items()
	return domain.CredentialStatus{
		Backend:   backend,
		Reason:    reason,
		Detail:    detail,
		HasSecret: err == nil && len(items) > 0,
		Locked:    locked,
	}
}

// keyringLockedDetail 是锁定态下的稳定说明(错误文本绝不含凭据材料)。
const keyringLockedDetail = "系统密钥环已锁定，解锁后才能读取已保存的凭据"

// keystoreLocked 询问 keystore 是否处于锁定态。查询失败按"未锁定"处理:
// 少一条提示总比把 UI 带偏强(通道不可用另有 unavailable 分支兜底)。
func keystoreLocked(ks keystore.Keystore) bool {
	if ks == nil {
		return false
	}
	l, err := ks.Locked()
	if err != nil {
		return false
	}
	return l
}

// UnlockCredentials 触发系统密钥环的原生解锁对话框(KWallet 钱包解锁框 /
// gnome-keyring 口令框)并等它结束,随后重新加载 secret store —— 解锁后
// 原先被 loadFailure 钉死的凭据才能重新读出来。
//
// 返回最新状态。用户取消对话框 / 解锁后仍锁定时 st.Locked 仍为 true,并
// 返回包装 keystore.ErrLocked 的错误,供 handler 映射成 409 unlock_failed。
func (a *App) UnlockCredentials() (domain.CredentialStatus, error) {
	ks := a.ActiveKeystore()
	if ks == nil {
		return a.CredentialStatus(), nil
	}
	if err := ks.Unlock(); err != nil {
		return a.CredentialStatus(), err
	}
	if err := a.Secrets().Reload(); err != nil {
		// 解锁成功但凭据仍读不出来:把最新状态交回去,错误照样透出(可能
		// 是 key 不在托管中 / blob 损坏 —— 与解锁无关的另一类问题)。
		log.Warn("credentials.unlock: 解锁后重新加载凭据失败", "error", err.Error())
	}
	st := a.CredentialStatus()
	if st.Locked {
		return st, fmt.Errorf("%w: 系统密钥环仍处于锁定状态", keystore.ErrLocked)
	}
	return st, nil
}

// loadFailureReason 把 secret 载入失败归到前端可分派的成因(取值见
// domain.CredentialStatus.Reason)。只有 ErrSecretDecryptionFailed —— 盘上
// 内容不是 v2 envelope(v1 遗留文件 / 未加密文件)—— 才算 format;那时密钥
// 服务是好的,报成 keystore 会把升级用户支使去装 keyring。其余(密钥缺失、
// 解封失败、文件 IO)都归 keystore,沿用既有的「检查密钥服务」文案。
func loadFailureReason(lf error) string {
	if errors.Is(lf, crypto.ErrSecretDecryptionFailed) {
		return "format"
	}
	return "keystore"
}

// 凭据重置的失败哨兵。HTTP handler 与 Wails 绑定共用同一份文案:
// 调用方把 err.Error() 拼在 "重置失败：" 之后即得稳定文案,底层原因只进
// 日志、不进响应体(错误文本绝不含凭据材料)。
var (
	ErrResetDeleteKey        = errors.New("无法删除系统密钥环中的主密钥")
	ErrResetEnsureKey        = errors.New("无法在系统密钥环中创建新主密钥")
	ErrResetStoreUnavailable = errors.New("凭据存储不可用")
	ErrResetStoreClear       = errors.New("无法清空凭据存储")
	ErrResetSettingsFlags    = errors.New("无法清理配置标记")
)

// ResetCredentials 执行破坏性重置:删除主密钥 → 建立新主密钥 → 清空凭据存储
// → 清理 settings 侧凭据标记。
//
// 顺序固定,任一步失败即返回对应哨兵(不做部分回滚):删 key 失败说明托管端
// 状态未知,此时继续建新 key 只会留下两把 key;清盘失败说明磁盘写不进去,
// 此时清 settings 标记会让「有凭据」的说法与磁盘事实脱节。
//
// 安卓此前没有这个出口(Wails 客户端直接抛 unsupported),而"盘上有 blob、
// key 不在托管中"在安卓只有重置能解 —— 所以它必须与 HTTP 路径共用这一份实现,
// 不能复制一份 Wails 版(两条路语义会漂移)。
func (a *App) ResetCredentials() error {
	ks := a.ActiveKeystore()
	if ks == nil {
		log.Error("credentials.reset: 平台 keystore 未注册")
		return ErrResetDeleteKey
	}
	if err := ks.DeleteMasterKey(); err != nil {
		log.Error("credentials.reset: 删除 master key 失败", "error", err.Error())
		return ErrResetDeleteKey
	}
	if err := ks.EnsureMasterKey(); err != nil {
		log.Error("credentials.reset: 重建 master key 失败", "error", err.Error())
		return ErrResetEnsureKey
	}

	store := a.Secrets()
	if lf := store.LoadFailure(); lf != nil {
		// 载入失败态(盘上 blob 解不开):Clear 会被写路径拒绝,原样放行只会把
		// 用户锁死在 500。Reset 是逃生通道 —— 直接物理清盘回到干净态。
		if err := store.Reset(); err != nil {
			log.Error("credentials.reset: 载入失败态清盘失败", "error", err.Error())
			return ErrResetStoreUnavailable
		}
	} else if err := store.Clear(); err != nil {
		log.Error("credentials.reset: 清空 secret store 失败", "error", err.Error())
		return ErrResetStoreClear
	}

	if a.Settings != nil {
		if err := a.Settings.ClearCredentialState(); err != nil {
			log.Error("credentials.reset: 清 settings 标记失败", "error", err.Error())
			return ErrResetSettingsFlags
		}
	}
	log.Info("credentials.reset ok")
	return nil
}

// 认证辅助方法。

// GenerateToken 生成 32 字节随机令牌并以 base64 字符串形式返回。
// 44 字符的 base64 对 bearer token 绰绰有余，且比 hex 编码更省。
func GenerateToken() string {
	return base64Raw(crypto.GenerateKey())
}
