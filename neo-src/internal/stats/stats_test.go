package stats

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"little-timer/internal/storage"
)

func setupStatsDB(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stats.db")
	mgr := storage.NewSqliteManager().Init(path)
	if err := mgr.Open(); err != nil {
		t.Fatalf("sqlite open: %v", err)
	}
	if err := mgr.Migrate(); err != nil {
		t.Fatalf("sqlite migrate: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr.DB()
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) int64 {
	t.Helper()
	res, err := db.Exec(q, args...)
	if err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}
	return id
}

type entryMap map[string]FocusEntry

func toEntryMap(entries []FocusEntry) entryMap {
	out := make(entryMap, len(entries))
	for _, e := range entries {
		out[e.Key] = e
	}
	return out
}

func TestQueryTaskStats(t *testing.T) {
	db := setupStatsDB(t)
	tz := time.FixedZone("UTC+8", 8*3600)
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, tz)
	to := time.Date(2026, 11, 8, 0, 0, 0, 0, tz)

	today := time.Now().In(tz)
	overdueDate := today.AddDate(0, 0, -1).Format("2006-01-02")
	futureDate := today.AddDate(0, 0, 5).Format("2006-01-02")

	p1 := mustExec(t, db, `INSERT INTO projects (name) VALUES (?)`, "工作")
	p2 := mustExec(t, db, `INSERT INTO projects (name) VALUES (?)`, "生活")
	g1 := mustExec(t, db, `INSERT INTO tags (name) VALUES (?)`, "urgent")
	g2 := mustExec(t, db, `INSERT INTO tags (name) VALUES (?)`, "home")

	insertTask := func(title, status string, projectID any, dueDate any, createdAt string, completedAt any) int64 {
		return mustExec(t, db,
			`INSERT INTO tasks (title, status, project_id, due_date, created_at, completed_at)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			title, status, projectID, dueDate, createdAt, completedAt)
	}
	tagTask := func(taskID, tagID int64) {
		mustExec(t, db, `INSERT INTO task_tags (task_id, tag_id) VALUES (?, ?)`, taskID, tagID)
	}

	// t1：范围内创建且完成；完成时间跨 tz 日期（UTC 11-01 17:00 → +8 为 11-02）。
	t1 := insertTask("写周报", "done", p1, nil, "2026-10-31 17:00:00", "2026-11-01 17:00:00+00:00")
	tagTask(t1, g1)
	tagTask(t1, g2)
	// t2：范围内创建，当前 open 且已逾期。
	t2 := insertTask("修 bug", "active", p1, overdueDate, "2026-11-05 00:00:00", nil)
	tagTask(t2, g1)
	// t3：范围外创建，未来到期；属于 p2/g2。
	t3 := insertTask("跑步", "active", p2, futureDate, "2026-10-20 00:00:00", nil)
	tagTask(t3, g2)
	// t4：范围内创建且完成（无项目无标签）；UTC 11-06 18:00 → +8 为 11-07。
	insertTask("整理笔记", "done", nil, nil, "2026-11-02 00:00:00", "2026-11-06 18:00:00+00:00")
	// t5：范围内创建，archived 且拥有过去 due_date；不应计入 open/逾期。
	insertTask("旧归档", "archived", p2, overdueDate, "2026-11-03 00:00:00", nil)
	// t6：紧贴 [from,to) 右边界外（UTC 11-07 16:00 == to）。
	insertTask("边界外", "done", p1, nil, "2026-11-08 00:00:00", "2026-11-07 16:00:00+00:00")
	// t7：范围外创建，inbox 逾期，无项目无标签。
	insertTask("收件箱逾期", "inbox", nil, overdueDate, "2026-10-01 00:00:00", nil)

	got, err := QueryTaskStats(db, from, to, tz)
	if err != nil {
		t.Fatalf("QueryTaskStats: %v", err)
	}
	if got.Created != 4 {
		t.Errorf("created = %d, want 4", got.Created)
	}
	if got.Completed != 2 {
		t.Errorf("completed = %d, want 2", got.Completed)
	}
	if got.OverdueOpen != 2 {
		t.Errorf("overdue_open = %d, want 2", got.OverdueOpen)
	}

	wantByDay := map[string]int{"2026-11-02": 1, "2026-11-07": 1}
	if len(got.CompletionByDay) != len(wantByDay) {
		t.Fatalf("completion_by_day = %+v, want %v", got.CompletionByDay, wantByDay)
	}
	for _, d := range got.CompletionByDay {
		if wantByDay[d.Date] != d.Count {
			t.Errorf("completion_by_day[%s] = %d, want %d", d.Date, d.Count, wantByDay[d.Date])
		}
	}

	if len(got.ByProject) != 2 {
		t.Fatalf("by_project = %+v, want 2 entries", got.ByProject)
	}
	if got.ByProject[0].ProjectID != p1 || got.ByProject[0].Name != "工作" ||
		got.ByProject[0].Completed != 1 || got.ByProject[0].Open != 1 {
		t.Errorf("by_project[0] = %+v, want {project_id:%d 工作 1/1}", got.ByProject[0], p1)
	}
	if got.ByProject[1].ProjectID != p2 || got.ByProject[1].Name != "生活" ||
		got.ByProject[1].Completed != 0 || got.ByProject[1].Open != 1 {
		t.Errorf("by_project[1] = %+v, want {project_id:%d 生活 0/1}", got.ByProject[1], p2)
	}

	if len(got.ByTag) != 2 {
		t.Fatalf("by_tag = %+v, want 2 entries", got.ByTag)
	}
	if got.ByTag[0].TagID != g1 || got.ByTag[0].Name != "urgent" ||
		got.ByTag[0].Completed != 1 || got.ByTag[0].Open != 1 {
		t.Errorf("by_tag[0] = %+v, want {tag_id:%d urgent 1/1}", got.ByTag[0], g1)
	}
	if got.ByTag[1].TagID != g2 || got.ByTag[1].Name != "home" ||
		got.ByTag[1].Completed != 1 || got.ByTag[1].Open != 1 {
		t.Errorf("by_tag[1] = %+v, want {tag_id:%d home 1/1}", got.ByTag[1], g2)
	}
}

func TestQueryTaskStats_EmptyRangeReturnsEmptySlices(t *testing.T) {
	db := setupStatsDB(t)
	tz := time.UTC
	from := time.Date(2030, 1, 1, 0, 0, 0, 0, tz)
	to := time.Date(2030, 1, 2, 0, 0, 0, 0, tz)

	got, err := QueryTaskStats(db, from, to, tz)
	if err != nil {
		t.Fatalf("QueryTaskStats: %v", err)
	}
	if got.Created != 0 || got.Completed != 0 || got.OverdueOpen != 0 {
		t.Errorf("counts = %+v, want all zero", got)
	}
	if got.CompletionByDay == nil || len(got.CompletionByDay) != 0 {
		t.Errorf("completion_by_day = %#v, want empty non-nil", got.CompletionByDay)
	}
	if got.ByProject == nil || len(got.ByProject) != 0 {
		t.Errorf("by_project = %#v, want empty non-nil", got.ByProject)
	}
	if got.ByTag == nil || len(got.ByTag) != 0 {
		t.Errorf("by_tag = %#v, want empty non-nil", got.ByTag)
	}
}

func TestQueryFocusStats(t *testing.T) {
	db := setupStatsDB(t)
	tz := time.FixedZone("UTC+8", 8*3600)
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, tz)
	to := time.Date(2026, 11, 4, 0, 0, 0, 0, tz)

	p1 := mustExec(t, db, `INSERT INTO projects (name) VALUES (?)`, "工作")
	p2 := mustExec(t, db, `INSERT INTO projects (name) VALUES (?)`, "生活")
	t1 := mustExec(t, db, `INSERT INTO tasks (title, status, project_id) VALUES (?, 'active', ?)`, "写报告", p1)
	t2 := mustExec(t, db, `INSERT INTO tasks (title, status, project_id) VALUES (?, 'active', ?)`, "跑步", p2)
	t3 := mustExec(t, db, `INSERT INTO tasks (title, status) VALUES (?, 'active')`, "阅读")

	insertSession := func(taskID any, started time.Time, elapsed int64, finished int) {
		mustExec(t, db,
			`INSERT INTO timer_sessions (task_id, mode, started_at, updated_at, is_finished, elapsed_seconds)
			 VALUES (?, 'stopwatch', ?, ?, ?, ?)`,
			taskID, started.Unix(), started.Unix(), finished, elapsed)
	}
	// s1: UTC 10-31 17:00 → +8 11-01 01:00, t1, 100s
	insertSession(t1, time.Date(2026, 10, 31, 17, 0, 0, 0, time.UTC), 100, 1)
	// s2: UTC 11-01 16:00 → +8 11-02 00:00, t1, 50s
	insertSession(t1, time.Date(2026, 11, 1, 16, 0, 0, 0, time.UTC), 50, 1)
	// s3: UTC 11-01 17:00 → +8 11-02 01:00, t2, 200s
	insertSession(t2, time.Date(2026, 11, 1, 17, 0, 0, 0, time.UTC), 200, 1)
	// s4: UTC 11-02 15:00 → +8 11-02 23:00, 无任务, 30s
	insertSession(nil, time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC), 30, 1)
	// s5: UTC 11-02 16:30 → +8 11-03 00:30, t3（无项目）, 70s
	insertSession(t3, time.Date(2026, 11, 2, 16, 30, 0, 0, time.UTC), 70, 1)
	// s6: 未结束，排除。
	insertSession(t1, time.Date(2026, 11, 1, 17, 0, 0, 0, time.UTC), 999, 0)
	// s7: 范围前，排除。
	insertSession(t1, from.Add(-time.Hour), 888, 1)
	// s8: 右边界 == to，排除。
	insertSession(t1, to, 777, 1)

	taskFocus, err := QueryFocusStats(db, from, to, "task")
	if err != nil {
		t.Fatalf("QueryFocusStats(task): %v", err)
	}
	if taskFocus.TotalSeconds != 450 {
		t.Errorf("total_seconds = %d, want 450", taskFocus.TotalSeconds)
	}
	if len(taskFocus.Entries) != 4 {
		t.Fatalf("task entries = %+v, want 4", taskFocus.Entries)
	}
	tm := toEntryMap(taskFocus.Entries)
	if e := tm[strconv.FormatInt(t1, 10)]; e.Label != "写报告" || e.Seconds != 150 {
		t.Errorf("task t1 entry = %+v, want label=写报告 seconds=150", e)
	}
	if e := tm[strconv.FormatInt(t2, 10)]; e.Label != "跑步" || e.Seconds != 200 {
		t.Errorf("task t2 entry = %+v, want label=跑步 seconds=200", e)
	}
	if e := tm[strconv.FormatInt(t3, 10)]; e.Label != "阅读" || e.Seconds != 70 {
		t.Errorf("task t3 entry = %+v, want label=阅读 seconds=70", e)
	}
	if e := tm["unassigned"]; e.Label != "unassigned" || e.Seconds != 30 {
		t.Errorf("task unassigned entry = %+v, want label=unassigned seconds=30", e)
	}

	projFocus, err := QueryFocusStats(db, from, to, "project")
	if err != nil {
		t.Fatalf("QueryFocusStats(project): %v", err)
	}
	if projFocus.TotalSeconds != 450 || len(projFocus.Entries) != 3 {
		t.Fatalf("project focus = %+v, want total 450 with 3 entries", projFocus)
	}
	pm := toEntryMap(projFocus.Entries)
	if e := pm[strconv.FormatInt(p1, 10)]; e.Label != "工作" || e.Seconds != 150 {
		t.Errorf("project p1 entry = %+v, want label=工作 seconds=150", e)
	}
	if e := pm[strconv.FormatInt(p2, 10)]; e.Label != "生活" || e.Seconds != 200 {
		t.Errorf("project p2 entry = %+v, want label=生活 seconds=200", e)
	}
	if e := pm["unassigned"]; e.Label != "unassigned" || e.Seconds != 100 {
		t.Errorf("project unassigned entry = %+v, want label=unassigned seconds=100", e)
	}

	dayFocus, err := QueryFocusStats(db, from, to, "day")
	if err != nil {
		t.Fatalf("QueryFocusStats(day): %v", err)
	}
	if dayFocus.TotalSeconds != 450 || len(dayFocus.Entries) != 3 {
		t.Fatalf("day focus = %+v, want total 450 with 3 entries", dayFocus)
	}
	dm := toEntryMap(dayFocus.Entries)
	if e := dm["2026-11-01"]; e.Label != "2026-11-01" || e.Seconds != 100 {
		t.Errorf("day 2026-11-01 entry = %+v, want 100", e)
	}
	if e := dm["2026-11-02"]; e.Label != "2026-11-02" || e.Seconds != 280 {
		t.Errorf("day 2026-11-02 entry = %+v, want 280", e)
	}
	if e := dm["2026-11-03"]; e.Label != "2026-11-03" || e.Seconds != 70 {
		t.Errorf("day 2026-11-03 entry = %+v, want 70", e)
	}
	if dayFocus.Entries[0].Key != "2026-11-01" || dayFocus.Entries[2].Key != "2026-11-03" {
		t.Errorf("day entries not sorted ascending: %+v", dayFocus.Entries)
	}
}

func TestQueryFocusStats_InvalidGroupBy(t *testing.T) {
	db := setupStatsDB(t)
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 1)
	_, err := QueryFocusStats(db, from, to, "week")
	if !errors.Is(err, ErrInvalidGroupBy) {
		t.Fatalf("err = %v, want ErrInvalidGroupBy", err)
	}
}
