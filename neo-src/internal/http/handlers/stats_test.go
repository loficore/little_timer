package handlers

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"little-timer/internal/http/app"
	"little-timer/internal/http/middleware"
	"little-timer/internal/stats"
)

func setupStatsRouter(t *testing.T, a *app.App) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("app", a)
		c.Next()
	})
	r.Use(middleware.RequireVersionForMutation())
	r.GET("/api/stats/tasks", StatsTasks)
	r.GET("/api/stats/focus", StatsFocus)
	return r
}

func insertStatsRow(t *testing.T, a *app.App, q string, args ...any) int64 {
	t.Helper()
	res, err := a.SQLite.DB().Exec(q, args...)
	if err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}
	return id
}

func TestStatsHTTP_DefaultRangeAndGroupBy(t *testing.T) {
	a := newTestApp(t)
	r := setupStatsRouter(t, a)

	// 默认 settings 时区为 UTC+8。
	tz := time.FixedZone("", 8*3600)
	now := time.Now().In(tz)
	todayNoon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, tz)
	oldNoon := todayNoon.AddDate(0, 0, -40)
	todayStr := todayNoon.Format("2006-01-02")
	oldStr := oldNoon.Format("2006-01-02")
	dueOverdue := todayNoon.AddDate(0, 0, -1).Format("2006-01-02")
	dbStored := func(tm time.Time) string { return tm.UTC().Format("2006-01-02 15:04:05") }

	pID := insertStatsRow(t, a, `INSERT INTO projects (name) VALUES (?)`, "工作")
	tagID := insertStatsRow(t, a, `INSERT INTO tags (name) VALUES (?)`, "urgent")
	recentID := insertStatsRow(t, a,
		`INSERT INTO tasks (title, status, project_id, created_at, completed_at) VALUES (?, 'done', ?, ?, ?)`,
		"最近完成", pID, dbStored(todayNoon), dbStored(todayNoon))
	insertStatsRow(t, a, `INSERT INTO task_tags (task_id, tag_id) VALUES (?, ?)`, recentID, tagID)
	insertStatsRow(t, a,
		`INSERT INTO tasks (title, status, project_id, created_at, completed_at) VALUES (?, 'done', ?, ?, ?)`,
		"很久以前", pID, dbStored(oldNoon), dbStored(oldNoon))
	insertStatsRow(t, a,
		`INSERT INTO tasks (title, status, due_date, created_at) VALUES (?, 'active', ?, ?)`,
		"逾期", dueOverdue, dbStored(todayNoon))
	insertStatsRow(t, a,
		`INSERT INTO timer_sessions (task_id, mode, started_at, updated_at, is_finished, elapsed_seconds)
		 VALUES (?, 'stopwatch', ?, ?, 1, 120)`,
		recentID, todayNoon.Unix(), todayNoon.Unix())
	insertStatsRow(t, a,
		`INSERT INTO timer_sessions (task_id, mode, started_at, updated_at, is_finished, elapsed_seconds)
		 VALUES (?, 'stopwatch', ?, ?, 1, 500)`,
		recentID, oldNoon.Unix(), oldNoon.Unix())

	// 默认范围（近 30 天，按 settings 时区）只包含今天的数据。
	w := doJSON(t, r, http.MethodGet, "/api/stats/tasks", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("tasks: code=%d body=%s", w.Code, w.Body.String())
	}
	var ts stats.TaskStats
	if err := json.Unmarshal(w.Body.Bytes(), &ts); err != nil {
		t.Fatalf("unmarshal TaskStats: %v", err)
	}
	if ts.Created != 2 || ts.Completed != 1 || ts.OverdueOpen != 1 {
		t.Errorf("stats = %+v, want created=2 completed=1 overdue_open=1", ts)
	}
	if len(ts.CompletionByDay) != 1 || ts.CompletionByDay[0].Date != todayStr || ts.CompletionByDay[0].Count != 1 {
		t.Errorf("completion_by_day = %+v, want [{%s 1}]", ts.CompletionByDay, todayStr)
	}
	if len(ts.ByProject) != 1 || ts.ByProject[0].ProjectID != pID || ts.ByProject[0].Completed != 1 || ts.ByProject[0].Open != 0 {
		t.Errorf("by_project = %+v, want pID=%d completed=1 open=0", ts.ByProject, pID)
	}
	if len(ts.ByTag) != 1 || ts.ByTag[0].TagID != tagID || ts.ByTag[0].Completed != 1 || ts.ByTag[0].Open != 0 {
		t.Errorf("by_tag = %+v, want tagID=%d completed=1 open=0", ts.ByTag, tagID)
	}

	// focus 默认 group_by=task 且默认近 30 天。
	w = doJSON(t, r, http.MethodGet, "/api/stats/focus", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("focus default: code=%d body=%s", w.Code, w.Body.String())
	}
	var fs stats.FocusStats
	if err := json.Unmarshal(w.Body.Bytes(), &fs); err != nil {
		t.Fatalf("unmarshal FocusStats: %v", err)
	}
	if fs.TotalSeconds != 120 || len(fs.Entries) != 1 ||
		fs.Entries[0].Key != strconv.FormatInt(recentID, 10) ||
		fs.Entries[0].Label != "最近完成" || fs.Entries[0].Seconds != 120 {
		t.Errorf("focus = %+v, want one entry for task %d with 120s", fs, recentID)
	}

	// 显式范围（含 40 天前），group_by=day 聚合两天。
	path := "/api/stats/focus?from=" + oldStr + "&to=" + todayStr + "&group_by=day"
	w = doJSON(t, r, http.MethodGet, path, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("focus explicit: code=%d body=%s", w.Code, w.Body.String())
	}
	fs = stats.FocusStats{}
	if err := json.Unmarshal(w.Body.Bytes(), &fs); err != nil {
		t.Fatalf("unmarshal FocusStats: %v", err)
	}
	if fs.TotalSeconds != 620 || len(fs.Entries) != 2 {
		t.Errorf("focus explicit = %+v, want total 620 with 2 day entries", fs)
	}
	byDay := map[string]int64{}
	for _, e := range fs.Entries {
		byDay[e.Key] = e.Seconds
	}
	if byDay[oldStr] != 500 || byDay[todayStr] != 120 {
		t.Errorf("focus days = %v, want %s=500 %s=120", byDay, oldStr, todayStr)
	}

	// 非法 group_by → 400。
	w = doJSON(t, r, http.MethodGet, "/api/stats/focus?group_by=week", nil)
	if w.Code != http.StatusBadRequest {
		t.Errorf("invalid group_by: code=%d body=%s, want 400", w.Code, w.Body.String())
	}

	// 非法日期 → 400。
	w = doJSON(t, r, http.MethodGet, "/api/stats/tasks?from=bad", nil)
	if w.Code != http.StatusBadRequest {
		t.Errorf("invalid from: code=%d body=%s, want 400", w.Code, w.Body.String())
	}
	w = doJSON(t, r, http.MethodGet, "/api/stats/tasks?from=2026-12-10&to=2026-12-01", nil)
	if w.Code != http.StatusBadRequest {
		t.Errorf("reversed range: code=%d body=%s, want 400", w.Code, w.Body.String())
	}
}
