package storage

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// v12FixtureSchemaSQL 是 schema v12 形状的建表语句：包含 v12 的 settings
// llm_* / daily_sweep_* 列、带 AI 列的 tasks、ai_jobs / daily_sweep_log /
// adoptions 三张 AI 表，以及尚未带 task_id 的 timer_sessions。
const v12FixtureSchemaSQL = `
CREATE TABLE habit_sets (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL CHECK(length(name) > 0 AND length(name) <= 100),
    description TEXT DEFAULT '',
    color TEXT NOT NULL DEFAULT '#6366f1',
    wallpaper TEXT DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE habits (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    set_id INTEGER,
    name TEXT NOT NULL CHECK(length(name) > 0 AND length(name) <= 100),
    goal_seconds INTEGER NOT NULL DEFAULT 0 CHECK(goal_seconds >= 0),
    goal_count INTEGER NOT NULL DEFAULT 0 CHECK(goal_count >= 0),
    color TEXT NOT NULL DEFAULT '#6366f1',
    wallpaper TEXT DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (set_id) REFERENCES habit_sets(id) ON DELETE SET NULL
);
CREATE TABLE sessions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    habit_id INTEGER NOT NULL,
    duration_seconds INTEGER NOT NULL DEFAULT 0 CHECK(duration_seconds >= 0),
    count INTEGER NOT NULL DEFAULT 0 CHECK(count >= 0),
    started_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    date TEXT NOT NULL,
    FOREIGN KEY (habit_id) REFERENCES habits(id) ON DELETE CASCADE
);
CREATE TABLE timer_sessions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    habit_id INTEGER,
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
);
CREATE TABLE settings (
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
 daily_sweep_enabled INTEGER NOT NULL DEFAULT 1 CHECK(daily_sweep_enabled IN (0,1)),
 daily_sweep_time TEXT NOT NULL DEFAULT '08:00',
 updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
 llm_provider TEXT NOT NULL DEFAULT 'openai_compat',
 llm_model TEXT NOT NULL DEFAULT 'deepseek-chat',
 llm_api_key_encrypted BLOB,
 llm_base_url TEXT NOT NULL DEFAULT '',
 llm_max_tokens INTEGER NOT NULL DEFAULT 2048,
 llm_timeout_seconds INTEGER NOT NULL DEFAULT 30
);
CREATE TABLE schema_version (
    version INTEGER PRIMARY KEY,
    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    description TEXT
);
CREATE TABLE tasks (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    parent_id INTEGER,
    raw_text TEXT DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    notes TEXT DEFAULT '',
    status TEXT NOT NULL DEFAULT 'inbox'
        CHECK(status IN ('inbox','active','done','archived','rejected')),
    due_date TEXT,
    scheduled_start INTEGER,
    scheduled_end INTEGER,
    pinned INTEGER NOT NULL DEFAULT 0 CHECK(pinned IN (0,1)),
    estimated_minutes INTEGER NOT NULL DEFAULT 0,
    order_index INTEGER NOT NULL DEFAULT 0,
    source TEXT NOT NULL DEFAULT 'manual',
    ai_status TEXT NOT NULL DEFAULT 'pending'
        CHECK(ai_status IN ('pending','processing','done','error')),
    ai_error TEXT,
    user_edited_title INTEGER NOT NULL DEFAULT 0 CHECK(user_edited_title IN (0,1)),
    version INTEGER NOT NULL DEFAULT 0,
    priority_score INTEGER NOT NULL DEFAULT 3 CHECK(priority_score BETWEEN 1 AND 5),
    urgency_score INTEGER NOT NULL DEFAULT 5 CHECK(urgency_score BETWEEN 1 AND 10),
    energy_required INTEGER NOT NULL DEFAULT 2 CHECK(energy_required BETWEEN 1 AND 3),
    context_tag TEXT NOT NULL DEFAULT 'general',
    blocked_by TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(blocked_by)),
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    parsed_at TIMESTAMP,
    FOREIGN KEY (parent_id) REFERENCES tasks(id) ON DELETE CASCADE
);
CREATE TABLE ai_jobs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id INTEGER NOT NULL,
    provider TEXT NOT NULL,
    model TEXT NOT NULL,
    status TEXT NOT NULL
        CHECK(status IN ('queued','running','success','failed')),
    request_payload TEXT NOT NULL,
    response_payload TEXT,
    error_message TEXT,
    input_tokens INTEGER,
    output_tokens INTEGER,
    attempts INTEGER NOT NULL DEFAULT 1,
    mode TEXT NOT NULL DEFAULT 'append' CHECK(mode IN ('append','replace','review')),
    started_at TIMESTAMP,
    finished_at TIMESTAMP,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);
CREATE TABLE daily_sweep_log (
    date TEXT PRIMARY KEY,
    swept_at TIMESTAMP NOT NULL,
    source TEXT NOT NULL CHECK(source IN ('cron','manual'))
);
CREATE TABLE adoptions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id INTEGER NOT NULL,
    ai_job_id INTEGER NOT NULL,
    change_id TEXT NOT NULL,
    version_before INTEGER NOT NULL,
    version_after INTEGER NOT NULL,
    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE,
    FOREIGN KEY (ai_job_id) REFERENCES ai_jobs(id) ON DELETE CASCADE
);
`

func seedV12Fixture(t *testing.T) *SqliteManager {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })

	if _, err := m.DB().Exec(v12FixtureSchemaSQL); err != nil {
		t.Fatalf("seed v12 schema: %v", err)
	}
	if _, err := m.DB().Exec(
		`INSERT INTO schema_version (version, description) VALUES (12, 'v12');`,
	); err != nil {
		t.Fatalf("seed version: %v", err)
	}
	// settings 行带自定义值，迁移后必须原样保留。
	if _, err := m.DB().Exec(
		`INSERT INTO settings (id, timezone, language, default_mode, theme_mode, wallpaper,
		   duration_seconds, log_level, log_enable_timestamp, log_tick_interval,
		   daily_sweep_enabled, daily_sweep_time,
		   llm_provider, llm_base_url, llm_model, llm_max_tokens, llm_timeout_seconds)
		 VALUES (1, 9, 'EN', 'stopwatch', 'light', '/wall.jpg',
		   1800, 'DEBUG', 0, 500,
		   0, '10:30',
		   'openai_compat', 'https://relay.example/v1', 'gpt-4o', 8000, 120);`,
	); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	// tasks：顶层含评分/blocked_by/排期；一条 rejected；一条子任务。
	if _, err := m.DB().Exec(
		`INSERT INTO tasks (id, parent_id, raw_text, title, notes, status, due_date,
		   scheduled_start, scheduled_end, pinned, estimated_minutes, order_index,
		   source, ai_status, ai_error, user_edited_title, version,
		   priority_score, urgency_score, energy_required, context_tag, blocked_by,
		   created_at, updated_at, parsed_at)
		 VALUES (1, NULL, 'raw-1', '顶层任务', '备注', 'active', '2026-12-31',
		   1000, 2000, 1, 45, 2,
		   'manual', 'done', 'boom', 1, 5,
		   4, 8, 3, '编码', '[2]',
		   '2026-12-01 00:00:00', '2026-12-02 00:00:00', '2026-12-01 01:00:00');`,
	); err != nil {
		t.Fatalf("seed task 1: %v", err)
	}
	if _, err := m.DB().Exec(
		`INSERT INTO tasks (id, parent_id, raw_text, title, status, source, ai_status, version)
		 VALUES (2, NULL, 'raw-2', '被拒任务', 'rejected', 'manual', 'error', 3);`,
	); err != nil {
		t.Fatalf("seed task 2: %v", err)
	}
	if _, err := m.DB().Exec(
		`INSERT INTO tasks (id, parent_id, raw_text, title, status, estimated_minutes, order_index, source, ai_status, version)
		 VALUES (3, 1, 'raw-3', '子任务', 'done', 10, 1, 'ai', 'done', 2);`,
	); err != nil {
		t.Fatalf("seed task 3: %v", err)
	}
	if _, err := m.DB().Exec(
		`INSERT INTO ai_jobs (id, task_id, provider, model, status, request_payload)
		 VALUES (1, 1, 'openai_compat', 'm', 'success', '{}');`,
	); err != nil {
		t.Fatalf("seed ai_jobs: %v", err)
	}
	if _, err := m.DB().Exec(
		`INSERT INTO adoptions (task_id, ai_job_id, change_id, version_before, version_after)
		 VALUES (1, 1, 'c1', 4, 5);`,
	); err != nil {
		t.Fatalf("seed adoptions: %v", err)
	}
	if _, err := m.DB().Exec(
		`INSERT INTO daily_sweep_log (date, swept_at, source) VALUES ('2026-12-29', CURRENT_TIMESTAMP, 'cron');`,
	); err != nil {
		t.Fatalf("seed daily_sweep_log: %v", err)
	}
	if _, err := m.DB().Exec(
		`INSERT INTO timer_sessions (id, mode, started_at, updated_at) VALUES (1, 'countdown', 111, 222);`,
	); err != nil {
		t.Fatalf("seed timer_sessions: %v", err)
	}
	return m
}

func v13TableExists(t *testing.T, db *sql.DB, table string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?;`, table,
	).Scan(&n); err != nil {
		t.Fatalf("query table %s: %v", table, err)
	}
	return n == 1
}

func v13IndexExists(t *testing.T, db *sql.DB, index string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?;`, index,
	).Scan(&n); err != nil {
		t.Fatalf("query index %s: %v", index, err)
	}
	return n == 1
}

func TestMigrateV12ToV13_PreservesData(t *testing.T) {
	m := seedV12Fixture(t)
	if err := m.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	db := m.DB()

	var version int
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_version;`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 13 {
		t.Errorf("schema version = %d, want 13 (CurrentSchemaVersion=%d)", version, CurrentSchemaVersion)
	}

	// AI 表必须已删除。
	for _, table := range []string{"ai_jobs", "adoptions", "daily_sweep_log"} {
		if v13TableExists(t, db, table) {
			t.Errorf("AI 表 %s 仍存在", table)
		}
	}
	// 新表必须存在。
	for _, table := range []string{"projects", "tags", "task_tags"} {
		if !v13TableExists(t, db, table) {
			t.Errorf("新表 %s 缺失", table)
		}
	}
	// AI 索引必须已删除；v13 新索引必须存在。
	for _, idx := range []string{
		"idx_tasks_ai_status",
		"idx_ai_jobs_task_id",
		"idx_ai_jobs_status_created",
		"idx_ai_jobs_in_flight",
		"idx_adoptions_idempotent",
	} {
		if v13IndexExists(t, db, idx) {
			t.Errorf("AI 索引 %s 仍存在", idx)
		}
	}
	for _, idx := range []string{
		"idx_tasks_project",
		"idx_tasks_completed_at",
		"idx_tasks_series",
		"idx_task_tags_tag",
		"idx_timer_sessions_task",
		"idx_timer_sessions_started",
	} {
		if !v13IndexExists(t, db, idx) {
			t.Errorf("v13 索引 %s 缺失", idx)
		}
	}

	// 任务数不变，rejected → archived，子任务 parent_id 保持。
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tasks;`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Errorf("tasks count = %d, want 3", count)
	}
	var status2 string
	if err := db.QueryRow(`SELECT status FROM tasks WHERE id=2;`).Scan(&status2); err != nil {
		t.Fatal(err)
	}
	if status2 != "archived" {
		t.Errorf("rejected 任务 status = %q, want archived", status2)
	}
	var parent3 sql.NullInt64
	if err := db.QueryRow(`SELECT parent_id FROM tasks WHERE id=3;`).Scan(&parent3); err != nil {
		t.Fatal(err)
	}
	if !parent3.Valid || parent3.Int64 != 1 {
		t.Errorf("子任务 parent_id = %v, want 1", parent3)
	}
	// 重建后 parent_id 自引用外键必须仍生效。
	if _, err := db.Exec(
		`INSERT INTO tasks (title, parent_id) VALUES ('孤儿', 99999);`,
	); err == nil {
		t.Error("tasks.parent_id 自引用外键在 v13 重建后失效")
	}

	// 任务字段保持。
	var (
		title, notes, status, source, contextTag, blockedBy string
		dueDate                                             sql.NullString
		schedStart, schedEnd                                sql.NullInt64
		pinned                                              int
		estMin, orderIdx, vers                              int64
		priority, urgency, energy                           int
		recurrenceRule                                      string
		recurrenceCount                                     int
		projectID                                           sql.NullInt64
		completedAt                                         sql.NullTime
		recurrenceUntil                                     sql.NullString
		recurrenceSeriesID                                  sql.NullInt64
	)
	if err := db.QueryRow(
		`SELECT title, notes, status, due_date, scheduled_start, scheduled_end, pinned,
		   estimated_minutes, order_index, source, version, priority_score, urgency_score,
		   energy_required, context_tag, blocked_by, project_id, completed_at,
		   recurrence_rule, recurrence_count, recurrence_until, recurrence_series_id
		 FROM tasks WHERE id=1;`,
	).Scan(
		&title, &notes, &status, &dueDate, &schedStart, &schedEnd, &pinned,
		&estMin, &orderIdx, &source, &vers, &priority, &urgency,
		&energy, &contextTag, &blockedBy, &projectID, &completedAt,
		&recurrenceRule, &recurrenceCount, &recurrenceUntil, &recurrenceSeriesID,
	); err != nil {
		t.Fatalf("read task 1: %v", err)
	}
	if title != "顶层任务" || notes != "备注" || status != "active" || source != "manual" {
		t.Errorf("task 1 basic fields changed: %q/%q/%q/%q", title, notes, status, source)
	}
	if !dueDate.Valid || dueDate.String != "2026-12-31" {
		t.Errorf("due_date = %v, want 2026-12-31", dueDate)
	}
	if !schedStart.Valid || schedStart.Int64 != 1000 || !schedEnd.Valid || schedEnd.Int64 != 2000 {
		t.Errorf("scheduled = %v/%v, want 1000/2000", schedStart, schedEnd)
	}
	if pinned != 1 || estMin != 45 || orderIdx != 2 || vers != 5 {
		t.Errorf("pinned/est/order/version = %d/%d/%d/%d", pinned, estMin, orderIdx, vers)
	}
	if priority != 4 || urgency != 8 || energy != 3 || contextTag != "编码" || blockedBy != "[2]" {
		t.Errorf("scores/context/blocked changed: %d/%d/%d/%q/%q",
			priority, urgency, energy, contextTag, blockedBy)
	}
	if projectID.Valid || completedAt.Valid || recurrenceRule != "" ||
		recurrenceCount != 0 || recurrenceUntil.Valid || recurrenceSeriesID.Valid {
		t.Errorf("new columns defaults wrong: %v/%v/%q/%d/%v/%v",
			projectID, completedAt, recurrenceRule, recurrenceCount, recurrenceUntil, recurrenceSeriesID)
	}

	// tasks 移除 AI 列。
	for _, col := range []string{"raw_text", "ai_status", "ai_error", "user_edited_title", "parsed_at"} {
		if hasColumn(db, "tasks", col) {
			t.Errorf("tasks 仍含 AI 列 %s", col)
		}
	}
	// v13 新列存在。
	for _, col := range []string{
		"project_id", "completed_at", "recurrence_rule",
		"recurrence_count", "recurrence_until", "recurrence_series_id",
	} {
		if !hasColumn(db, "tasks", col) {
			t.Errorf("tasks 缺少 v13 列 %s", col)
		}
	}
	// status CHECK 不再接受 rejected。
	if _, err := db.Exec(
		`INSERT INTO tasks (title, status) VALUES ('x', 'rejected');`,
	); err == nil {
		t.Error("v13 tasks.status CHECK 应拒绝 rejected")
	}

	// timer_sessions.task_id 存在、可空，既有行保留。
	if !hasColumn(db, "timer_sessions", "task_id") {
		t.Error("timer_sessions.task_id 缺失")
	}
	var taskID sql.NullInt64
	var startedAt, updatedAt int64
	if err := db.QueryRow(
		`SELECT task_id, started_at, updated_at FROM timer_sessions WHERE id=1;`,
	).Scan(&taskID, &startedAt, &updatedAt); err != nil {
		t.Fatalf("read timer_sessions: %v", err)
	}
	if taskID.Valid || startedAt != 111 || updatedAt != 222 {
		t.Errorf("timer_sessions row changed: task_id=%v started=%d updated=%d",
			taskID, startedAt, updatedAt)
	}
	if _, err := db.Exec(`UPDATE timer_sessions SET task_id=1 WHERE id=1;`); err != nil {
		t.Errorf("timer_sessions.task_id 应可写: %v", err)
	}

	// settings 移除 llm_* / daily_sweep_*，保留既有行与值。
	for _, col := range []string{
		"llm_provider", "llm_base_url", "llm_model", "llm_api_key_encrypted",
		"llm_max_tokens", "llm_timeout_seconds",
		"daily_sweep_enabled", "daily_sweep_time",
	} {
		if hasColumn(db, "settings", col) {
			t.Errorf("settings 仍含废弃列 %s", col)
		}
	}
	var (
		timezone    int64
		language    string
		defaultMode string
		themeMode   string
		wallpaper   string
		duration    int64
		logLevel    string
		logTS       bool
		logTick     int64
	)
	if err := db.QueryRow(
		`SELECT timezone, language, default_mode, theme_mode, wallpaper,
		   duration_seconds, log_level, log_enable_timestamp, log_tick_interval
		 FROM settings WHERE id=1;`,
	).Scan(&timezone, &language, &defaultMode, &themeMode, &wallpaper,
		&duration, &logLevel, &logTS, &logTick); err != nil {
		t.Fatalf("read settings: %v", err)
	}
	if timezone != 9 || language != "EN" || defaultMode != "stopwatch" ||
		themeMode != "light" || wallpaper != "/wall.jpg" || duration != 1800 ||
		logLevel != "DEBUG" || logTS || logTick != 500 {
		t.Errorf("settings row changed: tz=%d lang=%q mode=%q theme=%q wp=%q dur=%d log=%q/%v/%d",
			timezone, language, defaultMode, themeMode, wallpaper, duration, logLevel, logTS, logTick)
	}
}

func TestMigrateV12ToV13_Idempotent(t *testing.T) {
	m := seedV12Fixture(t)
	if err := m.Migrate(); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if err := m.Migrate(); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	db := m.DB()

	var version int
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_version;`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 13 {
		t.Errorf("schema version after second migrate = %d, want 13 (CurrentSchemaVersion=%d)", version, CurrentSchemaVersion)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tasks;`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Errorf("tasks count after second migrate = %d, want 3", count)
	}
	var status2 string
	if err := db.QueryRow(`SELECT status FROM tasks WHERE id=2;`).Scan(&status2); err != nil {
		t.Fatal(err)
	}
	if status2 != "archived" {
		t.Errorf("rejected 任务 status = %q, want archived", status2)
	}
	var timezone int64
	if err := db.QueryRow(`SELECT timezone FROM settings WHERE id=1;`).Scan(&timezone); err != nil {
		t.Fatal(err)
	}
	if timezone != 9 {
		t.Errorf("settings timezone = %d, want 9", timezone)
	}
}

func TestMigrateV12ToV13_FreshDB(t *testing.T) {
	m := openTempSqlite(t)
	db := m.DB()

	var version int
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_version;`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 13 {
		t.Errorf("fresh schema version = %d, want 13 (CurrentSchemaVersion=%d)", version, CurrentSchemaVersion)
	}
	for _, table := range []string{"ai_jobs", "adoptions", "daily_sweep_log"} {
		if v13TableExists(t, db, table) {
			t.Errorf("fresh DB 不应有 AI 表 %s", table)
		}
	}
	for _, table := range []string{"projects", "tags", "task_tags"} {
		if !v13TableExists(t, db, table) {
			t.Errorf("fresh DB 缺少表 %s", table)
		}
	}
	for _, col := range []string{"raw_text", "ai_status", "ai_error", "user_edited_title", "parsed_at"} {
		if hasColumn(db, "tasks", col) {
			t.Errorf("fresh tasks 不应含 AI 列 %s", col)
		}
	}
	for _, col := range []string{
		"project_id", "completed_at", "recurrence_rule",
		"recurrence_count", "recurrence_until", "recurrence_series_id",
	} {
		if !hasColumn(db, "tasks", col) {
			t.Errorf("fresh tasks 缺少 v13 列 %s", col)
		}
	}
	if !hasColumn(db, "timer_sessions", "task_id") {
		t.Error("fresh timer_sessions 缺少 task_id")
	}
	for _, col := range []string{
		"llm_provider", "llm_base_url", "llm_model", "llm_api_key_encrypted",
		"llm_max_tokens", "llm_timeout_seconds",
		"daily_sweep_enabled", "daily_sweep_time",
	} {
		if hasColumn(db, "settings", col) {
			t.Errorf("fresh settings 不应含废弃列 %s", col)
		}
	}
	for _, idx := range []string{
		"idx_tasks_project",
		"idx_tasks_completed_at",
		"idx_tasks_series",
		"idx_task_tags_tag",
		"idx_timer_sessions_task",
		"idx_timer_sessions_started",
	} {
		if !v13IndexExists(t, db, idx) {
			t.Errorf("fresh DB 缺少索引 %s", idx)
		}
	}
	for _, idx := range []string{
		"idx_tasks_ai_status",
		"idx_ai_jobs_task_id",
		"idx_ai_jobs_status_created",
		"idx_ai_jobs_in_flight",
		"idx_adoptions_idempotent",
	} {
		if v13IndexExists(t, db, idx) {
			t.Errorf("fresh DB 不应有 AI 索引 %s", idx)
		}
	}
}
