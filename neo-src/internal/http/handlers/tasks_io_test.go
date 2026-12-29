package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"little-timer/internal/http/app"
	"little-timer/internal/http/middleware"
	"little-timer/internal/tasks"
)

func setupTasksIORouter(t *testing.T, a *app.App) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("app", a)
		c.Next()
	})
	r.Use(middleware.RequireVersionForMutation())

	r.GET("/api/tasks/export", TasksExport)
	r.POST("/api/tasks/import", TasksImport)

	testRouterApp = a
	t.Cleanup(func() { testRouterApp = nil })
	return r
}

// TestTasksExportHTTP：GET /api/tasks/export 支持 json/markdown 及 Content-Type。
func TestTasksExportHTTP(t *testing.T) {
	a := newTestApp(t)
	r := setupTasksIORouter(t, a)

	pid, err := a.SQLite.Tasks().CreateProject("工作", "#112233", 0)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	due := "2026-12-31"
	ops := tasks.New(a.SQLite.Tasks())
	if _, err := ops.Create(tasks.CreateInput{
		Title:            "标题",
		Tags:             []string{"tag"},
		ProjectID:        &pid,
		DueDate:          &due,
		EstimatedMinutes: 30,
	}); err != nil {
		t.Fatalf("create task: %v", err)
	}

	w := doJSON(t, r, http.MethodGet, "/api/tasks/export?format=json", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("export json: code=%d body=%s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("json content-type=%q", ct)
	}
	var payload tasks.ExportPayload
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.Version != 1 || len(payload.Tasks) != 1 || len(payload.Projects) != 1 {
		t.Errorf("payload=%+v", payload)
	}

	w = doJSON(t, r, http.MethodGet, "/api/tasks/export?format=markdown", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("export markdown: code=%d body=%s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/markdown") {
		t.Errorf("markdown content-type=%q", ct)
	}
	want := "- [ ] 标题 #tag @project:工作 @due:2026-12-31 @est:30\n"
	if w.Body.String() != want {
		t.Errorf("markdown body=%q, want %q", w.Body.String(), want)
	}

	w = doJSON(t, r, http.MethodGet, "/api/tasks/export?format=xml", nil)
	if w.Code != http.StatusBadRequest {
		t.Errorf("invalid format: code=%d body=%s", w.Code, w.Body.String())
	}
}

// TestTasksImportHTTP：POST /api/tasks/import 支持 markdown 字符串、JSON 字符串/对象、
// body version 闸门、超限 400 import_too_large。
func TestTasksImportHTTP(t *testing.T) {
	a := newTestApp(t)
	r := setupTasksIORouter(t, a)

	// markdown 字符串
	w := doJSON(t, r, http.MethodPost, "/api/tasks/import", map[string]any{
		"format": "markdown",
		"data":   "- [ ] 任务A #tag @project:工作\n",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("import markdown: code=%d body=%s", w.Code, w.Body.String())
	}
	var res tasks.ImportResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if res.CreatedTasks != 1 || res.CreatedProjects != 1 || res.CreatedTags != 1 || len(res.Errors) != 0 {
		t.Fatalf("import markdown result=%+v", res)
	}

	// JSON 对象直接放在 data 字段
	w = doJSON(t, r, http.MethodPost, "/api/tasks/import", map[string]any{
		"format": "json",
		"data": map[string]any{
			"version": 1,
			"tasks":   []map[string]any{{"title": "对象任务", "status": "done"}},
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("import object: code=%d body=%s", w.Code, w.Body.String())
	}
	res = tasks.ImportResult{}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if res.CreatedTasks != 1 || len(res.Errors) != 0 {
		t.Fatalf("import object result=%+v", res)
	}

	// JSON 字符串形式
	w = doJSON(t, r, http.MethodPost, "/api/tasks/import", map[string]any{
		"format": "json",
		"data":   `{"tasks":[{"title":"字符串任务"}]}`,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("import json string: code=%d body=%s", w.Code, w.Body.String())
	}
	res = tasks.ImportResult{}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if res.CreatedTasks != 1 {
		t.Fatalf("import json string result=%+v", res)
	}

	// 仅通过 body version:0 通过 ConflictGuard（无 If-Match）
	body := `{"format":"markdown","data":"- [ ] 闸门任务\n","version":0}`
	req := httptest.NewRequest(http.MethodPost, "/api/tasks/import", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("body version gate: code=%d body=%s", rec.Code, rec.Body.String())
	}
	res = tasks.ImportResult{}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if res.CreatedTasks != 1 {
		t.Fatalf("body version gate result=%+v", res)
	}

	// 超限：>5000 行 -> 400 import_too_large
	big := strings.Repeat("- [ ] 任务\n", 5001)
	w = doJSON(t, r, http.MethodPost, "/api/tasks/import", map[string]any{
		"format": "markdown",
		"data":   big,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("too large: code=%d body=%s", w.Code, w.Body.String())
	}
	var errResp struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if errResp.Code != "import_too_large" {
		t.Errorf("code=%q, want import_too_large (body=%s)", errResp.Code, w.Body.String())
	}
}
