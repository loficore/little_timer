// Package storage — SqliteManager：顶层连接生命周期。
//
// 协调 migration / health / crud / habit 各子管理器；备份单独放在
// internal/storage/backup 处理。
//
// 数据库文件打开后加固为 0600。连接级 PRAGMA（外键、WAL、busy_timeout）
// 全部由 DSN 参数下发，对连接池里每一条连接生效。
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"little-timer/internal/log"

	_ "github.com/mattn/go-sqlite3"
)

// sqliteDriverName 是 `mattn/go-sqlite3` 自注册的名字。保留具名常量是为了
// 将来换驱动（如纯 Go 的 modernc.org/sqlite）只需改一行。
const sqliteDriverName = "sqlite3"

// sqliteDSN 构造 mattn/go-sqlite3 的 DSN。
//
// 参数对连接池里的**每一条**连接生效 —— 这是让外键等连接级 PRAGMA
// 不随连接池扩容而失效的唯一方式。
//
// DSN 是 URI 形态，路径里的 ? 会被驱动当成参数分隔符、# 会被 SQLite
// 当成 fragment 起点，% 则是转义引导符。三者必须先按 URI 规则转义，
// 否则会打开错误的文件（甚至悄悄建出一个新库）。
func sqliteDSN(dbPath string) string {
	escaped := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(dbPath)
	return fmt.Sprintf("file:%s?_foreign_keys=on&_journal_mode=WAL&_busy_timeout=5000", escaped)
}

// SqliteError 表示 SQLite 管理器可能返回的存储层错误。
type SqliteError string

const (
	ErrDatabaseOpenFailed   SqliteError = "database open failed"
	ErrDatabaseNotConnected SqliteError = "database not connected"
)

func (e SqliteError) Error() string { return string(e) }

// SqliteManager 管理 SQLite 连接生命周期并协调各存储子模块。
// 必须先调用 Init() 再调用 Open()；打开子模块的任意 CRUD 方法前必须先
// 调用 Open()。
type SqliteManager struct {
	dbPath string

	// 子管理器 —— 由 Init() 填充。
	migration *MigrationManager
	health    *HealthCheckManager
	crud      *CrudManager
	habitSets *HabitSetCrud
	habits    *HabitCrud
	timers    *TimerSessionCrud
	aiTasks   *AITasksCrud
	// v12:GTD Daily Sweep 子管理器。
	dailySweep *DailySweepCrud
	adoptions  *AdoptionCrud

	db *sql.DB // Open() 成功前为 nil
}

// NewSqliteManager 构造一个未初始化的 SqliteManager。使用前需先 Init 设置路径，再 Open 打开文件。
func NewSqliteManager() *SqliteManager {
	return &SqliteManager{}
}

// Init 设置数据库路径并构造各存储子模块。
//
// `dbPath` 可为绝对或相对路径；相对路径按当前工作目录解析
// （与 Go 的 `database/sql` 行为一致）。
func (m *SqliteManager) Init(dbPath string) *SqliteManager {
	m.dbPath = dbPath
	m.migration = NewMigrationManager()
	m.health = NewHealthCheckManager()
	m.crud = NewCrudManager()
	m.habitSets = NewHabitSetCrud()
	m.habits = NewHabitCrud()
	m.timers = NewTimerSessionCrud()
	m.aiTasks = NewAITasksCrud()
	m.dailySweep = NewDailySweepCrud()
	m.adoptions = NewAdoptionCrud()
	return m
}

// Open 打开 SQLite 数据库文件并完成子模块接线与初始化检查。
// 文件以 Create|ReadWrite 打开、加固为 0600、启用外键、把 *sql.DB
// 接入每个子管理器，并执行 migration + 健康检查。幂等：第二次
// Open() 是 no-op。
//
// 错误向上抛出，由调用方决定如何应对。
func (m *SqliteManager) Open() error {
	if m.dbPath == "" {
		log.Error("storage.open failed", "error", "Init(dbPath) must be called before Open()")
		return errors.New("storage: Init(dbPath) must be called before Open()")
	}
	if m.db != nil {
		return nil // 已打开
	}

	// 确保父目录存在。
	if dir := filepath.Dir(m.dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			// 目录已存在时 MkdirAll 返回 EEXIST；这没问题。
			// 其他错误都是硬错误。
			if !errors.Is(err, os.ErrExist) {
				log.Error("storage.open failed", "db_path", m.dbPath, "error", err.Error())
				return fmt.Errorf("%w: mkdir %s: %w", ErrDatabaseOpenFailed, dir, err)
			}
		}
		// 尽力 chmod 为 0700。这里的错误不致命 —— 真正与安全相关的是
		// 对 DB 文件本身的权限加固。
		_ = os.Chmod(dir, 0o700)
	}

	// 打开 SQLite 文件。
	//
	// 连接参数走 DSN：mattn/go-sqlite3 在**每条**连接建立时执行这些
	// PRAGMA。此前用 db.Exec("PRAGMA foreign_keys = ON") 只作用于当时
	// 借出的那一条物理连接 —— 连接池后续新建的连接外键是 OFF，
	// tasks / sessions / adoptions 的外键约束会静默失效。
	//
	//   _foreign_keys=on   每条连接都开外键
	//   _journal_mode=WAL  读写不互相阻塞（WAL 是库文件的持久属性）
	//   _busy_timeout=5000 并发写最多等 5s，而不是立刻报 SQLITE_BUSY
	db, err := sql.Open(sqliteDriverName, sqliteDSN(m.dbPath))
	if err != nil {
		log.Error("storage.open failed", "db_path", m.dbPath, "error", err.Error())
		return fmt.Errorf("%w: %w", ErrDatabaseOpenFailed, err)
	}
	// SQLite 是单写者模型：连接数不必大。上限同时限制了连接池的总
	// page cache 占用（每连接约 2 MB 默认值）。
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	// Ping 强制真正建连，这样在我们尝试 chmod 之前文件已落盘。
	if err := db.Ping(); err != nil {
		_ = db.Close()
		log.Error("storage.open failed", "db_path", m.dbPath, "error", err.Error())
		return fmt.Errorf("%w: ping: %w", ErrDatabaseOpenFailed, err)
	}

	// 把文件加固为 0600。
	if err := os.Chmod(m.dbPath, 0o600); err != nil {
		// 不致命但值得暴露 —— 这是安全步骤。警告走共享 logger。
		log.Warn("storage.chmod", "db_path", m.dbPath, "error", err.Error())
	}

	m.db = db

	// 接入子管理器。
	m.migration.SetDB(db)
	m.health.SetDB(db)
	m.crud.SetDB(db)
	m.habitSets.SetDB(db)
	m.habits.SetDB(db)
	m.timers.SetDB(db)
	m.aiTasks.SetDB(db)
	m.dailySweep.SetDB(db)
	m.adoptions.SetDB(db)

	log.Info("storage.open", "db_path", m.dbPath)
	return nil
}

// Migrate 执行迁移检查并按需建表。
func (m *SqliteManager) Migrate() error {
	if m.db == nil {
		return ErrDatabaseNotConnected
	}
	start := time.Now()
	err := m.migration.CheckAndMigrate()
	log.Info("storage.migrate", "duration_ms", time.Since(start).Milliseconds())
	return err
}

// Close 关闭底层 *sql.DB 并清空子模块的句柄引用。
func (m *SqliteManager) Close() error {
	if m.db == nil {
		return nil
	}
	err := m.db.Close()
	m.db = nil

	// 清空子管理器句柄，让 Close 之后的操作干净地失败，
	// 而不是在过期的 *sql.DB 上继续操作。
	m.migration.SetDB(nil)
	m.health.SetDB(nil)
	m.crud.SetDB(nil)
	m.habitSets.SetDB(nil)
	m.habits.SetDB(nil)
	m.timers.SetDB(nil)
	m.aiTasks.SetDB(nil)
	m.dailySweep.SetDB(nil)
	m.adoptions.SetDB(nil)
	return err
}

// 便捷访问器 —— 供 storage.go 中 SqliteManager.SaveSettings / LoadSettings
// 以及测试使用。

// DB 返回底层 *sql.DB，未打开时返回 nil。
func (m *SqliteManager) DB() *sql.DB { return m.db }

// Migration 返回迁移子模块。
func (m *SqliteManager) Migration() *MigrationManager { return m.migration }

// Health 返回健康检查子模块。
func (m *SqliteManager) Health() *HealthCheckManager { return m.health }

// Crud 返回 settings 行 CRUD 子模块。
func (m *SqliteManager) Crud() *CrudManager { return m.crud }

// HabitSets 返回 habit_sets 子模块。
func (m *SqliteManager) HabitSets() *HabitSetCrud { return m.habitSets }

// Habits 返回 habits 子模块。
func (m *SqliteManager) Habits() *HabitCrud { return m.habits }

// Timers 返回 timer-sessions 子模块。
func (m *SqliteManager) Timers() *TimerSessionCrud { return m.timers }

// AITasks 返回 tasks / task_subtasks / ai_jobs 子模块。
func (m *SqliteManager) AITasks() *AITasksCrud { return m.aiTasks }

// DailySweep 返回 daily_sweep_log + settings 的 daily_sweep_* 子模块。
func (m *SqliteManager) DailySweep() *DailySweepCrud { return m.dailySweep }

// Adoptions 返回 adoptions 表子模块。
func (m *SqliteManager) Adoptions() *AdoptionCrud { return m.adoptions }

// IsOpen 报告底层 *sql.DB 是否已连接。
func (m *SqliteManager) IsOpen() bool { return m.db != nil }
