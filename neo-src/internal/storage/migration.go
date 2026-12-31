// Package storage —— schema 迁移。
//
// SQL CREATE TABLE 语句定义了磁盘契约。不要重新格式化或“优化”它们 ——
// 既有数据库必须保持可读，改动一律走新的 schema 版本，绝不直接编辑这些字符串。
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
)

// CurrentSchemaVersion 是本构建目标针对的 schema 版本。
const CurrentSchemaVersion = 13

// MigrationError 是迁移失败的类型化哨兵错误。
type MigrationError string

const (
	ErrInvalidSchemaVersion MigrationError = "invalid schema version"
	ErrMigrationFailed      MigrationError = "migration failed"
	ErrTableCreationFailed  MigrationError = "table creation failed"
)

func (e MigrationError) Error() string { return string(e) }

// 规范 schema SQL。以包级常量存放；改动这些字符串会破坏既有数据库 ——
// 要改请新增 schema 版本。

const schemaVersionTableSQL = `CREATE TABLE IF NOT EXISTS schema_version (
    version INTEGER PRIMARY KEY,
    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    description TEXT
);`

const healthCheckTableSQL = `CREATE TABLE IF NOT EXISTS health_check (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    last_check TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    status TEXT NOT NULL DEFAULT 'healthy',
    checksum TEXT,
    record_count INTEGER DEFAULT 0
);`

const habitSetsTableSQL = `CREATE TABLE IF NOT EXISTS habit_sets (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL CHECK(length(name) > 0 AND length(name) <= 100),
    description TEXT DEFAULT '',
    color TEXT NOT NULL DEFAULT '#6366f1',
    wallpaper TEXT DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);`

const habitsTableSQL = `CREATE TABLE IF NOT EXISTS habits (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    set_id INTEGER,
    name TEXT NOT NULL CHECK(length(name) > 0 AND length(name) <= 100),
    goal_seconds INTEGER NOT NULL DEFAULT 0 CHECK(goal_seconds >= 0),
    goal_count INTEGER NOT NULL DEFAULT 0 CHECK(goal_count >= 0),
    color TEXT NOT NULL DEFAULT '#6366f1',
    wallpaper TEXT DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (set_id) REFERENCES habit_sets(id) ON DELETE SET NULL
);`

// habitsRebuildV9SQL 是 v8 → v9 迁移时用来替换旧 habits 表的临时表。
// 除了表名为 habits_new,列定义必须与 habitsTableSQL 保持一致:SQLite 无法
// 用 ALTER COLUMN 去除 NOT NULL,只能建新表 → 拷数据 → 删旧表 → 改名。
const habitsRebuildV9SQL = `CREATE TABLE habits_new (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    set_id INTEGER,
    name TEXT NOT NULL CHECK(length(name) > 0 AND length(name) <= 100),
    goal_seconds INTEGER NOT NULL DEFAULT 0 CHECK(goal_seconds >= 0),
    goal_count INTEGER NOT NULL DEFAULT 0 CHECK(goal_count >= 0),
    color TEXT NOT NULL DEFAULT '#6366f1',
    wallpaper TEXT DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (set_id) REFERENCES habit_sets(id) ON DELETE SET NULL
);`

// tasksTableSQL 是 v9 引入的统一任务树(待办与日程合一),自引用 parent_id。
// v13:移除 AI 列，新增项目/完成时间/重复字段，状态收敛为 inbox/active/done/archived。
const tasksTableSQL = `CREATE TABLE IF NOT EXISTS tasks (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    parent_id INTEGER,
    title TEXT NOT NULL DEFAULT '',
    notes TEXT DEFAULT '',
    status TEXT NOT NULL DEFAULT 'inbox'
        CHECK(status IN ('inbox','active','done','archived')),
    due_date TEXT,
    scheduled_start INTEGER,
    scheduled_end INTEGER,
    pinned INTEGER NOT NULL DEFAULT 0 CHECK(pinned IN (0,1)),
    estimated_minutes INTEGER NOT NULL DEFAULT 0,
    order_index INTEGER NOT NULL DEFAULT 0,
    source TEXT NOT NULL DEFAULT 'manual',
    -- v11:乐观锁 + 5 维调度评分(见 scheduler 设计 §3.1)
    version INTEGER NOT NULL DEFAULT 0,
    priority_score INTEGER NOT NULL DEFAULT 3 CHECK(priority_score BETWEEN 1 AND 5),
    urgency_score INTEGER NOT NULL DEFAULT 5 CHECK(urgency_score BETWEEN 1 AND 10),
    energy_required INTEGER NOT NULL DEFAULT 2 CHECK(energy_required BETWEEN 1 AND 3),
    context_tag TEXT NOT NULL DEFAULT 'general',
    blocked_by TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(blocked_by)),
    -- v13:项目/完成时间/重复
    project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
    completed_at TIMESTAMP,
    recurrence_rule TEXT NOT NULL DEFAULT '',
    recurrence_count INTEGER NOT NULL DEFAULT 0 CHECK(recurrence_count >= 0),
    recurrence_until TEXT,
    recurrence_series_id INTEGER,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (parent_id) REFERENCES tasks(id) ON DELETE CASCADE
);`

// tasksRebuildV13SQL 是 v12 → v13 迁移时用来替换旧 tasks 表的临时表。
// 除表名为 tasks_new 外，列定义必须与 tasksTableSQL 保持一致。
const tasksRebuildV13SQL = `CREATE TABLE tasks_new (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    parent_id INTEGER,
    title TEXT NOT NULL DEFAULT '',
    notes TEXT DEFAULT '',
    status TEXT NOT NULL DEFAULT 'inbox'
        CHECK(status IN ('inbox','active','done','archived')),
    due_date TEXT,
    scheduled_start INTEGER,
    scheduled_end INTEGER,
    pinned INTEGER NOT NULL DEFAULT 0 CHECK(pinned IN (0,1)),
    estimated_minutes INTEGER NOT NULL DEFAULT 0,
    order_index INTEGER NOT NULL DEFAULT 0,
    source TEXT NOT NULL DEFAULT 'manual',
    version INTEGER NOT NULL DEFAULT 0,
    priority_score INTEGER NOT NULL DEFAULT 3 CHECK(priority_score BETWEEN 1 AND 5),
    urgency_score INTEGER NOT NULL DEFAULT 5 CHECK(urgency_score BETWEEN 1 AND 10),
    energy_required INTEGER NOT NULL DEFAULT 2 CHECK(energy_required BETWEEN 1 AND 3),
    context_tag TEXT NOT NULL DEFAULT 'general',
    blocked_by TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(blocked_by)),
    project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
    completed_at TIMESTAMP,
    recurrence_rule TEXT NOT NULL DEFAULT '',
    recurrence_count INTEGER NOT NULL DEFAULT 0 CHECK(recurrence_count >= 0),
    recurrence_until TEXT,
    recurrence_series_id INTEGER,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (parent_id) REFERENCES tasks(id) ON DELETE CASCADE
);`

// projectsTableSQL / tagsTableSQL / taskTagsTableSQL 是 v13 待办模型的新表。
const projectsTableSQL = `CREATE TABLE IF NOT EXISTS projects (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE CHECK(length(name) BETWEEN 1 AND 100),
    color TEXT NOT NULL DEFAULT '#6366f1',
    order_index INTEGER NOT NULL DEFAULT 0,
    archived_at TIMESTAMP,
    version INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);`

const tagsTableSQL = `CREATE TABLE IF NOT EXISTS tags (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE COLLATE NOCASE CHECK(length(name) BETWEEN 1 AND 50),
    color TEXT NOT NULL DEFAULT '#64748b',
    version INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);`

const taskTagsTableSQL = `CREATE TABLE IF NOT EXISTS task_tags (
    task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    tag_id  INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY (task_id, tag_id)
);`

const sessionsTableSQL = `CREATE TABLE IF NOT EXISTS sessions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    habit_id INTEGER NOT NULL,
    duration_seconds INTEGER NOT NULL DEFAULT 0 CHECK(duration_seconds >= 0),
    count INTEGER NOT NULL DEFAULT 0 CHECK(count >= 0),
    started_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    date TEXT NOT NULL,
    FOREIGN KEY (habit_id) REFERENCES habits(id) ON DELETE CASCADE
);`

const timerSessionsTableSQL = `CREATE TABLE IF NOT EXISTS timer_sessions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    habit_id INTEGER,
    task_id INTEGER REFERENCES tasks(id) ON DELETE SET NULL,
    mode TEXT NOT NULL CHECK(mode IN ('countdown', 'stopwatch')),
    started_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    is_running INTEGER NOT NULL DEFAULT 0,
    is_finished INTEGER NOT NULL DEFAULT 0,
    is_paused INTEGER NOT NULL DEFAULT 0,
    elapsed_seconds INTEGER NOT NULL DEFAULT 0,
    paused_total_seconds INTEGER NOT NULL DEFAULT 0,
    pause_started_at INTEGER,
    last_synced_at INTEGER,
    remaining_seconds INTEGER,
    work_duration INTEGER NOT NULL DEFAULT 0,
    rest_duration INTEGER NOT NULL DEFAULT 0,
    loop_count INTEGER NOT NULL DEFAULT 0,
    current_round INTEGER NOT NULL DEFAULT 0,
    in_rest INTEGER NOT NULL DEFAULT 0,
    FOREIGN KEY (habit_id) REFERENCES habits(id) ON DELETE SET NULL
);`

const settingsTableSQL = `CREATE TABLE IF NOT EXISTS settings (
 id INTEGER PRIMARY KEY CHECK (id = 1),
 timezone INTEGER NOT NULL CHECK(timezone >= -12 AND timezone <= 14),
 language TEXT NOT NULL CHECK(length(language) >= 1 AND length(language) <= 10),
 default_mode TEXT NOT NULL CHECK(default_mode IN ('countdown', 'stopwatch')),
 theme_mode TEXT NOT NULL CHECK(length(theme_mode) <= 20),
 wallpaper TEXT DEFAULT '',
 duration_seconds INTEGER NOT NULL CHECK(duration_seconds >= 1 AND duration_seconds <= 86400),
 countdown_loop BOOLEAN NOT NULL DEFAULT 0,
 countdown_loop_count INTEGER NOT NULL DEFAULT 0 CHECK(countdown_loop_count >= 0 AND countdown_loop_count <= 1000),
 countdown_loop_interval INTEGER NOT NULL DEFAULT 0 CHECK(countdown_loop_interval >= 0 AND countdown_loop_interval <= 3600),
 stopwatch_max_seconds INTEGER NOT NULL DEFAULT 86400 CHECK(stopwatch_max_seconds > 0 AND stopwatch_max_seconds <= 31536000),
 log_level TEXT NOT NULL CHECK(length(log_level) <= 10),
 log_enable_timestamp BOOLEAN NOT NULL DEFAULT 1,
 log_tick_interval INTEGER NOT NULL DEFAULT 1000 CHECK(log_tick_interval >= 100 AND log_tick_interval <= 10000),
 updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP);`

// requiredTables 列出 verifyTablesExist 检查的表。任何变动都必须两边同步。
var requiredTables = []string{
	"habit_sets",
	"habits",
	"sessions",
	"projects",
	"tags",
	"tasks",
	"task_tags",
	"timer_sessions",
	"settings",
	"schema_version",
	"backup_config",
}

// indexes 与 schema 一同创建，用于查询性能。
var indexes = []struct {
	Name string
	SQL  string
}{
	{"idx_habits_set_id", "CREATE INDEX IF NOT EXISTS idx_habits_set_id ON habits(set_id);"},
	{"idx_habits_name", "CREATE INDEX IF NOT EXISTS idx_habits_name ON habits(name);"},
	{"idx_sessions_habit_id", "CREATE INDEX IF NOT EXISTS idx_sessions_habit_id ON sessions(habit_id);"},
	{"idx_sessions_date", "CREATE INDEX IF NOT EXISTS idx_sessions_date ON sessions(date);"},
	{"idx_settings_timezone", "CREATE INDEX IF NOT EXISTS idx_settings_timezone ON settings(timezone);"},
	{"idx_settings_language", "CREATE INDEX IF NOT EXISTS idx_settings_language ON settings(language);"},
	{"idx_health_check_status", "CREATE INDEX IF NOT EXISTS idx_health_check_status ON health_check(status);"},
	{"idx_timer_sessions_habit_id", "CREATE INDEX IF NOT EXISTS idx_timer_sessions_habit_id ON timer_sessions(habit_id);"},
	{"idx_timer_sessions_is_running", "CREATE INDEX IF NOT EXISTS idx_timer_sessions_is_running ON timer_sessions(is_running);"},
	{"idx_timer_sessions_task", "CREATE INDEX IF NOT EXISTS idx_timer_sessions_task ON timer_sessions(task_id);"},
	{"idx_timer_sessions_started", "CREATE INDEX IF NOT EXISTS idx_timer_sessions_started ON timer_sessions(started_at);"},
	{"idx_tasks_parent", "CREATE INDEX IF NOT EXISTS idx_tasks_parent ON tasks(parent_id, order_index);"},
	{"idx_tasks_status", "CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);"},
	{"idx_tasks_scheduled", "CREATE INDEX IF NOT EXISTS idx_tasks_scheduled ON tasks(scheduled_start);"},
	// v13:项目/完成时间/重复系列查询索引。
	{"idx_tasks_project", "CREATE INDEX IF NOT EXISTS idx_tasks_project ON tasks(project_id);"},
	{"idx_tasks_completed_at", "CREATE INDEX IF NOT EXISTS idx_tasks_completed_at ON tasks(completed_at);"},
	{"idx_tasks_series", "CREATE INDEX IF NOT EXISTS idx_tasks_series ON tasks(recurrence_series_id);"},
	{"idx_task_tags_tag", "CREATE INDEX IF NOT EXISTS idx_task_tags_tag ON task_tags(tag_id);"},
}

// backupConfigTableSQL 是 v7 的 backup_config 表（带 v8 凭据列）。
// 供 recreateSingleTable 使用；不属于初始 schema。
const backupConfigTableSQL = `CREATE TABLE IF NOT EXISTS backup_config (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    target_type TEXT NOT NULL DEFAULT 'local',
    enabled BOOLEAN NOT NULL DEFAULT 0,
    auto_backup BOOLEAN NOT NULL DEFAULT 0,
    auto_backup_interval INTEGER NOT NULL DEFAULT 86400,
    local_path TEXT,
    webdav_url TEXT,
    webdav_username TEXT,
    webdav_password_encrypted BLOB,
    s3_endpoint TEXT,
    s3_bucket TEXT,
    s3_region TEXT,
    s3_access_key_encrypted BLOB,
    s3_secret_key_encrypted BLOB,
    s3_path_prefix TEXT,
    has_master_password INTEGER NOT NULL DEFAULT 0,
    credentials_unlock_time INTEGER NOT NULL DEFAULT 0,
    credential_unlock_attempts INTEGER NOT NULL DEFAULT 0,
    credential_locked_until INTEGER NOT NULL DEFAULT 0,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);`

// MigrationManager 负责 schema 版本检测 + 建表。它不持有 *sql.DB；
// 由 SqliteManager 通过 SetDB 接线。
type MigrationManager struct {
	db *sql.DB
}

// NewMigrationManager 返回空的 MigrationManager。使用前先调用 SetDB。
func NewMigrationManager() *MigrationManager {
	return &MigrationManager{}
}

// SetDB 接入 *sql.DB。
func (m *MigrationManager) SetDB(db *sql.DB) { m.db = db }

// CheckAndMigrate 检测 schema 版本并把数据库带到最新。
//
// 步骤：
//
//  1. 创建 schema_version 表。
//  2. 读取当前版本。
//  3. 全新 DB → createTables；已是最新 → no-op；较旧的 DB → 原样接受，
//     交给校验环节重建缺失的表（我们不重放 v0→v8 的每一步历史迁移）。
//  4. 校验必需表齐全；重建缺失的表。
func (m *MigrationManager) CheckAndMigrate() error {
	if m.db == nil {
		return ErrTableCreationFailed
	}

	if _, err := m.db.Exec(schemaVersionTableSQL); err != nil {
		return fmt.Errorf("%w: schema_version: %w", ErrTableCreationFailed, err)
	}

	currentVersion, err := m.getSchemaVersion()
	if err != nil {
		return fmt.Errorf("%w: read version: %w", ErrMigrationFailed, err)
	}

	switch {
	case currentVersion == 0:
		// 全新数据库 —— 一次性建出完整 v8 schema。
		if err := m.createTables(); err != nil {
			return err
		}
		if err := m.setSchemaVersion(CurrentSchemaVersion); err != nil {
			return err
		}

	case currentVersion == CurrentSchemaVersion:
		// 已是最新 —— 什么都不做。

	case currentVersion < CurrentSchemaVersion:
		// 发现较旧的 DB。不重放逐版本迁移；每个缺失的表都由下面的
		// 校验环节重建，已处于已知 schema 的 DB 会原样通过校验。
		// 升级完成后 bump schema_version(见下方 needsVersionBump)。

	default:
		// currentVersion > CurrentSchemaVersion。
		return fmt.Errorf("%w: db is at v%d, app supports v%d",
			ErrInvalidSchemaVersion, currentVersion, CurrentSchemaVersion)
	}

	if err := m.verifyTablesExist(); err != nil {
		return err
	}
	// 幂等的 v8 → v9 升级:重建 habits(set_id 可空) + 兜底建索引。
	// 对全新 DB 这些检查全部 no-op。(v9 曾添加的 llm_* 列已在 v13 移除，
	// 不再补写。)
	if err := m.migrateV8ToV9(); err != nil {
		return err
	}
	// 幂等的 v10 → v11 升级:tasks 补 version + 5 维评分列(fresh DB 走
	// tasksTableSQL 已含,addColumnIfMissing 会自动跳过)。
	if err := m.migrateV10ToV11(); err != nil {
		return err
	}
	// 幂等的 v12 → v13 升级:删除 AI 表/列/索引，重建 tasks，新增待办模型
	// 表/列/索引。fresh DB 走 createTables 已是 v13，本步骤为 no-op。
	if err := m.migrateV12ToV13(); err != nil {
		return err
	}

	// 旧 DB 升级后必须把 schema_version 推进到 CurrentSchemaVersion,
	// 否则它永远停留在旧版本号,下次启动重复走升级分支(当前幂等所以安全,
	// 但未来按版本分派的迁移会误分类)。fresh DB 已在上面写过,不重复写。
	if currentVersion != 0 && currentVersion < CurrentSchemaVersion {
		return m.setSchemaVersion(CurrentSchemaVersion)
	}
	return nil
}

// migrateV10ToV11 把 v10 DB 幂等地带到 v11:tasks 补 version 乐观锁列 +
// 5 维调度评分列(priority_score / urgency_score / energy_required /
// context_tag / blocked_by)。fresh DB 走 tasksTableSQL 已含这些列,
// addColumnIfMissing 会自动跳过,故为 no-op。
//
// 注:此处 ADD COLUMN 带 CHECK 约束(SQLite ≥3.25 支持在 ADD COLUMN 上声明
// CHECK);fresh 与 upgrade 路径的 tasks 表定义保持一致。
func (m *MigrationManager) migrateV10ToV11() error {
	if err := m.addColumnIfMissing("tasks", "version",
		"INTEGER NOT NULL DEFAULT 0"); err != nil {
		return fmt.Errorf("%w: add tasks.version: %w", ErrMigrationFailed, err)
	}
	if err := m.addColumnIfMissing("tasks", "priority_score",
		"INTEGER NOT NULL DEFAULT 3 CHECK(priority_score BETWEEN 1 AND 5)"); err != nil {
		return fmt.Errorf("%w: add tasks.priority_score: %w", ErrMigrationFailed, err)
	}
	if err := m.addColumnIfMissing("tasks", "urgency_score",
		"INTEGER NOT NULL DEFAULT 5 CHECK(urgency_score BETWEEN 1 AND 10)"); err != nil {
		return fmt.Errorf("%w: add tasks.urgency_score: %w", ErrMigrationFailed, err)
	}
	if err := m.addColumnIfMissing("tasks", "energy_required",
		"INTEGER NOT NULL DEFAULT 2 CHECK(energy_required BETWEEN 1 AND 3)"); err != nil {
		return fmt.Errorf("%w: add tasks.energy_required: %w", ErrMigrationFailed, err)
	}
	if err := m.addColumnIfMissing("tasks", "context_tag",
		"TEXT NOT NULL DEFAULT 'general'"); err != nil {
		return fmt.Errorf("%w: add tasks.context_tag: %w", ErrMigrationFailed, err)
	}
	if err := m.addColumnIfMissing("tasks", "blocked_by",
		"TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(blocked_by))"); err != nil {
		return fmt.Errorf("%w: add tasks.blocked_by: %w", ErrMigrationFailed, err)
	}
	return nil
}

// migrateV12ToV13 把 v12 DB 幂等地带到 v13:
//   - 建 projects / tags / task_tags 新表；
//   - 删除 AI 索引与 ai_jobs / adoptions / daily_sweep_log 表；
//   - 重建 tasks（移除 AI 列、新增待办列、rejected → archived）；
//   - timer_sessions 新增可空 task_id 外键列；
//   - settings 删除 llm_* / daily_sweep_* 废弃列；
//   - 幂等创建 v13 索引。
//
// 所有步骤均带存在性检查，对 fresh DB（已是 v13）以及重复调用均为 no-op。
func (m *MigrationManager) migrateV12ToV13() error {
	// 1. 新表（IF NOT EXISTS，幂等）。
	for _, s := range []struct {
		name string
		sql  string
	}{
		{"projects", projectsTableSQL},
		{"tags", tagsTableSQL},
		{"task_tags", taskTagsTableSQL},
	} {
		if _, err := m.db.Exec(s.sql); err != nil {
			return fmt.Errorf("%w: create %s: %w", ErrTableCreationFailed, s.name, err)
		}
	}

	// 2. 删除 AI 相关索引（再删表；IF EXISTS 幂等）。
	for _, idx := range []string{
		"idx_tasks_ai_status",
		"idx_ai_jobs_task_id",
		"idx_ai_jobs_status_created",
		"idx_ai_jobs_in_flight",
		"idx_adoptions_idempotent",
	} {
		if _, err := m.db.Exec("DROP INDEX IF EXISTS " + idx + ";"); err != nil {
			return fmt.Errorf("%w: drop index %s: %w", ErrMigrationFailed, idx, err)
		}
	}

	// 3. 删除 AI 相关表（adoptions 先于 ai_jobs，避免外键引用顺序问题）。
	for _, table := range []string{"adoptions", "ai_jobs", "daily_sweep_log"} {
		if _, err := m.db.Exec("DROP TABLE IF EXISTS " + table + ";"); err != nil {
			return fmt.Errorf("%w: drop table %s: %w", ErrMigrationFailed, table, err)
		}
	}

	// 4. 重建 tasks（以 ai_status 是否存在判定是否需要重建，保证幂等）。
	hasAI, err := m.columnExists("tasks", "ai_status")
	if err != nil {
		return fmt.Errorf("%w: inspect tasks: %w", ErrMigrationFailed, err)
	}
	if hasAI {
		if err := m.rebuildTasksV13(); err != nil {
			return err
		}
	}

	// 5. timer_sessions.task_id（可空外键）。
	if err := m.addColumnIfMissing("timer_sessions", "task_id",
		"INTEGER REFERENCES tasks(id) ON DELETE SET NULL"); err != nil {
		return fmt.Errorf("%w: add timer_sessions.task_id: %w", ErrMigrationFailed, err)
	}

	// 6. settings 删除已废弃的 LLM / Daily Sweep 列（逐列存在性检查）。
	for _, col := range []string{
		"llm_provider", "llm_base_url", "llm_model", "llm_api_key_encrypted",
		"llm_max_tokens", "llm_timeout_seconds",
		"daily_sweep_enabled", "daily_sweep_time",
	} {
		if err := m.dropColumnIfExists("settings", col); err != nil {
			return fmt.Errorf("%w: drop settings.%s: %w", ErrMigrationFailed, col, err)
		}
	}

	// 6b. settings 补齐 Bearer token 鉴权持久化列（幂等；fresh 与升级 DB
	// 都走这里，保证重启后 auth 开关与 token 仍然生效）。
	if err := m.addColumnIfMissing("settings", "auth_enabled",
		"INTEGER NOT NULL DEFAULT 0 CHECK(auth_enabled IN (0,1))"); err != nil {
		return fmt.Errorf("%w: add settings.auth_enabled: %w", ErrMigrationFailed, err)
	}
	if err := m.addColumnIfMissing("settings", "auth_token",
		"TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("%w: add settings.auth_token: %w", ErrMigrationFailed, err)
	}

	// 7. v13 索引（IF NOT EXISTS，幂等）。
	for _, sql := range []string{
		"CREATE INDEX IF NOT EXISTS idx_tasks_parent ON tasks(parent_id, order_index);",
		"CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);",
		"CREATE INDEX IF NOT EXISTS idx_tasks_scheduled ON tasks(scheduled_start);",
		"CREATE INDEX IF NOT EXISTS idx_tasks_project ON tasks(project_id);",
		"CREATE INDEX IF NOT EXISTS idx_tasks_completed_at ON tasks(completed_at);",
		"CREATE INDEX IF NOT EXISTS idx_tasks_series ON tasks(recurrence_series_id);",
		"CREATE INDEX IF NOT EXISTS idx_task_tags_tag ON task_tags(tag_id);",
		"CREATE INDEX IF NOT EXISTS idx_timer_sessions_task ON timer_sessions(task_id);",
		"CREATE INDEX IF NOT EXISTS idx_timer_sessions_started ON timer_sessions(started_at);",
	} {
		if _, err := m.db.Exec(sql); err != nil {
			return fmt.Errorf("%w: create v13 index: %w", ErrMigrationFailed, err)
		}
	}
	return nil
}

// rebuildTasksV13 用 SQLite 标准"建新表 → 拷数据 → 删旧表 → 改名"手法
// 把 tasks 升级到 v13 形态（去 AI 列、加待办列、rejected → archived）。
// 在单连接上关闭外键后执行，避免自引用 FK 与 task_tags 引用在 DROP 时受阻。
func (m *MigrationManager) rebuildTasksV13() error {
	conn, err := m.db.Conn(context.Background())
	if err != nil {
		return fmt.Errorf("%w: acquire conn: %w", ErrMigrationFailed, err)
	}
	defer conn.Close()

	stmts := []string{
		`PRAGMA foreign_keys = OFF;`,
		`BEGIN;`,
		tasksRebuildV13SQL,
		`INSERT INTO tasks_new (
		    id, parent_id, title, notes, status, due_date,
		    scheduled_start, scheduled_end, pinned, estimated_minutes,
		    order_index, source, version, priority_score, urgency_score,
		    energy_required, context_tag, blocked_by, created_at, updated_at)
		 SELECT
		    id, parent_id, title, notes,
		    CASE WHEN status = 'rejected' THEN 'archived' ELSE status END,
		    due_date, scheduled_start, scheduled_end, pinned, estimated_minutes,
		    order_index, source, version, priority_score, urgency_score,
		    energy_required, context_tag, blocked_by, created_at, updated_at
		 FROM tasks;`,
		`DROP TABLE tasks;`,
		`ALTER TABLE tasks_new RENAME TO tasks;`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_parent ON tasks(parent_id, order_index);`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_scheduled ON tasks(scheduled_start);`,
		`COMMIT;`,
		`PRAGMA foreign_keys = ON;`,
	}
	for _, s := range stmts {
		if _, err := conn.ExecContext(context.Background(), s); err != nil {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK;`)
			_, _ = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON;`)
			return fmt.Errorf("%w: rebuild tasks (%s): %w", ErrMigrationFailed, firstLine(s), err)
		}
	}
	return nil
}

// getSchemaVersion 读取 `SELECT MAX(version) FROM schema_version`。
// 空表返回 0（MAX 对空行集结果是 NULL）。
func (m *MigrationManager) getSchemaVersion() (int, error) {
	var v sql.NullInt64
	if err := m.db.QueryRow(`SELECT MAX(version) FROM schema_version;`).Scan(&v); err != nil {
		return 0, err
	}
	if !v.Valid {
		return 0, nil
	}
	return int(v.Int64), nil
}

// setSchemaVersion 插入新的 schema_version 行。
func (m *MigrationManager) setSchemaVersion(version int) error {
	_, err := m.db.Exec(
		`INSERT INTO schema_version (version, description) VALUES (?, ?);`,
		version, "Little Timer Database Schema",
	)
	return err
}

// createTables 执行 schema 中的每条 CREATE TABLE，然后是索引，
// 最后播种默认 settings 行。
//
// CREATE TABLE 字符串与 verifyTablesExist 的重建路径用的是逐字节相同的
// 常量，因此任何漂移都会立刻暴露。
func (m *MigrationManager) createTables() error {
	steps := []struct {
		name string
		sql  string
	}{
		{"health_check", healthCheckTableSQL},
		{"habit_sets", habitSetsTableSQL},
		{"habits", habitsTableSQL},
		{"sessions", sessionsTableSQL},
		{"projects", projectsTableSQL},
		{"tags", tagsTableSQL},
		{"tasks", tasksTableSQL},
		{"task_tags", taskTagsTableSQL},
		{"timer_sessions", timerSessionsTableSQL},
		{"settings", settingsTableSQL},
	}
	for _, s := range steps {
		if _, err := m.db.Exec(s.sql); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrTableCreationFailed, s.name, err)
		}
	}

	if err := m.createIndexes(); err != nil {
		return err
	}

	if err := m.initializeDefaultSettings(); err != nil {
		return err
	}
	return nil
}

// createIndexes 创建 indexes 中的全部索引（尽力而为，失败记日志不致命；
// 迁移关键路径会在 migrateV12ToV13 中显式创建并传播错误）。
func (m *MigrationManager) createIndexes() error {
	for _, idx := range indexes {
		if _, err := m.db.Exec(idx.SQL); err != nil {
			slog.Warn("migration.index skipped", "index", idx.Name, "error", err.Error())
		}
	}
	return nil
}

// initializeDefaultSettings 在 `settings` 为空时播种 id=1 行。
func (m *MigrationManager) initializeDefaultSettings() error {
	var count int64
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM settings WHERE id = 1;`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	_, err := m.db.Exec(
		`INSERT INTO settings (id, timezone, language, default_mode, theme_mode, duration_seconds, countdown_loop, countdown_loop_count, countdown_loop_interval, stopwatch_max_seconds, log_level, log_enable_timestamp, log_tick_interval)
		 VALUES (1, 8, 'ZH', 'countdown', 'dark', 1500, 0, 0, 0, 86400, 'INFO', 1, 1000);`,
	)
	return err
}

// verifyTablesExist 对每张必需表执行 `SELECT 1 FROM <table> LIMIT 1`，
// 失败的表一律重建。
func (m *MigrationManager) verifyTablesExist() error {
	for _, table := range requiredTables {
		q := fmt.Sprintf("SELECT 1 FROM %s LIMIT 1;", table)
		if _, err := m.db.Exec(q); err == nil {
			continue
		}
		// 表缺失或不可读 —— 尝试重建。
		if rerr := m.recreateSingleTable(table); rerr != nil {
			return rerr
		}
	}
	return nil
}

// recreateSingleTable 用规范 SQL 字符串重建单张表。
func (m *MigrationManager) recreateSingleTable(name string) error {
	switch name {
	case "habit_sets":
		_, err := m.db.Exec(habitSetsTableSQL)
		return err
	case "habits":
		_, err := m.db.Exec(habitsTableSQL)
		return err
	case "sessions":
		_, err := m.db.Exec(sessionsTableSQL)
		return err
	case "timer_sessions":
		_, err := m.db.Exec(timerSessionsTableSQL)
		return err
	case "settings":
		_, err := m.db.Exec(settingsTableSQL)
		return err
	case "schema_version":
		_, err := m.db.Exec(schemaVersionTableSQL)
		return err
	case "backup_config":
		_, err := m.db.Exec(backupConfigTableSQL)
		return err
	case "tasks":
		_, err := m.db.Exec(tasksTableSQL)
		return err
	case "projects":
		_, err := m.db.Exec(projectsTableSQL)
		return err
	case "tags":
		_, err := m.db.Exec(tagsTableSQL)
		return err
	case "task_tags":
		_, err := m.db.Exec(taskTagsTableSQL)
		return err
	default:
		return fmt.Errorf("%w: unknown table %s", ErrTableCreationFailed, name)
	}
}

// migrateV8ToV9 把 v8 数据库带到 v9 状态（仅保留 habits.set_id 可空重建与
// 索引兜底；v9 曾添加的 llm_* 列已在 v13 移除，不再补写）。所有操作都是
// 幂等的，fresh DB 上调用也是 no-op。
func (m *MigrationManager) migrateV8ToV9() error {
	// 1. habits.set_id 由 NOT NULL 变为可空。SQLite 无法 ALTER COLUMN，
	//    唯一办法是建新表 → 拷数据 → 改名。先检查是否需要。
	nullable, err := m.columnIsNullable("habits", "set_id")
	if err != nil {
		return fmt.Errorf("%w: inspect habits: %w", ErrMigrationFailed, err)
	}
	if !nullable {
		if err := m.rebuildHabitsNullable(); err != nil {
			return err
		}
	}

	// 2. 兜底建索引(新表可能由 verifyTablesExist 重建,索引不会跟着重建)。
	if err := m.createIndexes(); err != nil {
		return err
	}

	return nil
}

// columnIsNullable 报告表的指定列是否允许 NULL(notnull=0)。
func (m *MigrationManager) columnIsNullable(table, column string) (bool, error) {
	rows, err := m.db.Query(`PRAGMA table_info(` + table + `);`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return notnull == 0, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return false, fmt.Errorf("column %s.%s not found", table, column)
}

// columnExists 通过 PRAGMA table_info 检查指定表的列是否存在。
func (m *MigrationManager) columnExists(table, column string) (bool, error) {
	rows, err := m.db.Query(`PRAGMA table_info(` + table + `);`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return false, nil
}

// addColumnIfMissing 在指定表上添加一列;若列已存在则 no-op。
func (m *MigrationManager) addColumnIfMissing(table, column, def string) error {
	exists, err := m.columnExists(table, column)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	_, err = m.db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s;`, table, column, def))
	return err
}

// dropColumnIfExists 在指定表上删除一列;若列不存在则 no-op。
// SQLite ≥3.35 支持 ALTER TABLE ... DROP COLUMN（go-sqlite3 内置 3.45+）。
func (m *MigrationManager) dropColumnIfExists(table, column string) error {
	exists, err := m.columnExists(table, column)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	_, err = m.db.Exec(fmt.Sprintf(`ALTER TABLE %s DROP COLUMN %s;`, table, column))
	return err
}

// rebuildHabitsNullable 用 SQLite 的标准"建新表 → 拷数据 → 删旧表 → 改名"
// 手法把 habits 表升级到 set_id 可空的 v9 形态。在单连接上执行,绕开外键
// 约束检查。
func (m *MigrationManager) rebuildHabitsNullable() error {
	conn, err := m.db.Conn(context.Background())
	if err != nil {
		return fmt.Errorf("%w: acquire conn: %w", ErrMigrationFailed, err)
	}
	defer conn.Close()

	stmts := []string{
		`PRAGMA foreign_keys = OFF;`,
		`BEGIN;`,
		habitsRebuildV9SQL,
		`INSERT INTO habits_new (id, set_id, name, goal_seconds, goal_count, color, wallpaper, created_at)
		 SELECT id, set_id, name, goal_seconds, goal_count, color, wallpaper, created_at FROM habits;`,
		`DROP TABLE habits;`,
		`ALTER TABLE habits_new RENAME TO habits;`,
		`CREATE INDEX IF NOT EXISTS idx_habits_set_id ON habits(set_id);`,
		`CREATE INDEX IF NOT EXISTS idx_habits_name ON habits(name);`,
		`COMMIT;`,
		`PRAGMA foreign_keys = ON;`,
	}
	for _, s := range stmts {
		if _, err := conn.ExecContext(context.Background(), s); err != nil {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK;`)
			return fmt.Errorf("%w: rebuild habits (%s): %w", ErrMigrationFailed, firstLine(s), err)
		}
	}
	return nil
}

// firstLine 取 SQL 语句第一行(去掉前导空白),用于错误信息更易读。
func firstLine(s string) string {
	for i, r := range s {
		if r == '\n' {
			return s[:i]
		}
	}
	return s
}

// IsMigrationFailed 是小辅助函数，让调用方无需为了比较而引入 errors.As，
// 就能测试哨兵错误类型。
func IsMigrationFailed(err error) bool {
	return errors.Is(err, ErrMigrationFailed)
}
