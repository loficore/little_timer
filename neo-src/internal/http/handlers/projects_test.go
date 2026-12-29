package handlers

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"little-timer/internal/http/app"
	"little-timer/internal/http/middleware"
)

// setupProjectsRouter 注册 /api/projects* 路由并挂 ConflictGuard。
func setupProjectsRouter(t *testing.T, a *app.App) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("app", a)
		c.Next()
	})
	r.Use(middleware.RequireVersionForMutation())

	r.GET("/api/projects", ProjectList)
	r.POST("/api/projects", ProjectCreate)
	r.PATCH("/api/projects/:id", ProjectUpdate)
	r.DELETE("/api/projects/:id", ProjectDelete)

	testRouterApp = a
	t.Cleanup(func() { testRouterApp = nil })
	return r
}

func createProject(t *testing.T, r *gin.Engine, body map[string]any) ProjectDTO {
	t.Helper()
	w := doJSON(t, r, http.MethodPost, "/api/projects", body)
	if w.Code != http.StatusOK {
		t.Fatalf("create project: code=%d body=%s", w.Code, w.Body.String())
	}
	var p ProjectDTO
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatalf("unmarshal project: %v", err)
	}
	if p.ID == 0 {
		t.Fatalf("project id missing: %s", w.Body.String())
	}
	return p
}

// TestProjectHTTPCRUD：HTTP 层创建→列表→改名→归档→删除。
func TestProjectHTTPCRUD(t *testing.T) {
	a := newTestApp(t)
	r := setupProjectsRouter(t, a)

	p := createProject(t, r, map[string]any{"name": "工作", "color": "#112233", "order_index": 1})
	if p.Name != "工作" || p.Color != "#112233" || p.OrderIndex != 1 || p.Version != 0 {
		t.Fatalf("created=%+v", p)
	}
	path := "/api/projects/" + strconv.FormatInt(p.ID, 10)

	// 列表
	w := doJSON(t, r, http.MethodGet, "/api/projects", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list: code=%d body=%s", w.Code, w.Body.String())
	}
	var list []ProjectDTO
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(list) != 1 || list[0].ID != p.ID {
		t.Fatalf("list=%+v, want one project id=%d", list, p.ID)
	}

	// 改名（doJSON 自动注入当前 version 0）
	w = doJSON(t, r, http.MethodPatch, path, map[string]any{"version": 0, "name": "新名字"})
	if w.Code != http.StatusOK {
		t.Fatalf("rename: code=%d body=%s", w.Code, w.Body.String())
	}
	var renamed ProjectDTO
	_ = json.Unmarshal(w.Body.Bytes(), &renamed)
	if renamed.Name != "新名字" || renamed.Version != 1 {
		t.Fatalf("renamed=%+v, want name=新名字 version=1", renamed)
	}

	// 归档
	w = doJSON(t, r, http.MethodPatch, path, map[string]any{"version": 1, "archived": true})
	if w.Code != http.StatusOK {
		t.Fatalf("archive: code=%d body=%s", w.Code, w.Body.String())
	}
	var archived ProjectDTO
	_ = json.Unmarshal(w.Body.Bytes(), &archived)
	if archived.ArchivedAt == nil || archived.Version != 2 {
		t.Fatalf("archived=%+v, want archived_at non-nil version=2", archived)
	}

	// 默认列表隐藏归档项目，include_archived=true 可见。
	w = doJSON(t, r, http.MethodGet, "/api/projects", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 0 {
		t.Fatalf("default list=%+v, want empty", list)
	}
	w = doJSON(t, r, http.MethodGet, "/api/projects?include_archived=true", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("include_archived: code=%d body=%s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 1 || list[0].ID != p.ID {
		t.Fatalf("include_archived list=%+v, want one project", list)
	}

	// 删除（doJSON 自动注入当前 version 2）→ {success:true}
	w = doJSON(t, r, http.MethodDelete, path, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("delete: code=%d body=%s", w.Code, w.Body.String())
	}
	var delResp struct {
		Success bool `json:"success"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &delResp); err != nil || !delResp.Success {
		t.Fatalf("delete body=%s, want success=true", w.Body.String())
	}
	w = doJSON(t, r, http.MethodGet, "/api/projects?include_archived=true", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 0 {
		t.Fatalf("list after delete=%+v, want empty", list)
	}
}

// TestProjectHTTPVersionEnforcement：body version 强制与 409/400 路径。
func TestProjectHTTPVersionEnforcement(t *testing.T) {
	a := newTestApp(t)
	r := setupProjectsRouter(t, a)

	// 创建：仅 body version=0（无 If-Match）通过闸门。
	w := doJSONNoIfMatch(t, r, http.MethodPost, "/api/projects", map[string]any{
		"name": "项目", "version": 0,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create body version: code=%d body=%s", w.Code, w.Body.String())
	}
	var p ProjectDTO
	_ = json.Unmarshal(w.Body.Bytes(), &p)
	path := "/api/projects/" + strconv.FormatInt(p.ID, 10)

	// 缺 version 且无 If-Match → 400 闸门。
	w = doJSONNoIfMatch(t, r, http.MethodPatch, path, map[string]any{"name": "x"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing version: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}

	// body version 0 更新成功 → version=1。
	w = doJSONNoIfMatch(t, r, http.MethodPatch, path, map[string]any{
		"version": 0, "name": "改名",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("body version patch: code=%d body=%s", w.Code, w.Body.String())
	}

	// 再用过期 body version=0 → 409 version_conflict。
	w = doJSONNoIfMatch(t, r, http.MethodPatch, path, map[string]any{
		"version": 0, "name": "过期",
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("stale patch: code=%d, want 409; body=%s", w.Code, w.Body.String())
	}
	var conflict struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &conflict); err != nil || conflict.Code != "version_conflict" {
		t.Fatalf("conflict body=%s, want code version_conflict", w.Body.String())
	}

	// 过期 version 删除 → 409。
	w = doJSONNoIfMatch(t, r, http.MethodDelete, path, map[string]any{"version": 0})
	if w.Code != http.StatusConflict {
		t.Fatalf("stale delete: code=%d, want 409; body=%s", w.Code, w.Body.String())
	}
}

// TestProjectHTTPValidationErrors：空名 400 invalid_project；重名 409 project_name_taken。
func TestProjectHTTPValidationErrors(t *testing.T) {
	a := newTestApp(t)
	r := setupProjectsRouter(t, a)

	w := doJSON(t, r, http.MethodPost, "/api/projects", map[string]any{"name": "  "})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty name: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}
	var errResp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil || errResp.Code != "invalid_project" || errResp.Success {
		t.Fatalf("empty name body=%s, want code invalid_project", w.Body.String())
	}

	createProject(t, r, map[string]any{"name": "唯一"})

	w = doJSON(t, r, http.MethodPost, "/api/projects", map[string]any{"name": "唯一"})
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate name: code=%d, want 409; body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil || errResp.Code != "project_name_taken" {
		t.Fatalf("duplicate body=%s, want code project_name_taken", w.Body.String())
	}

	// 改名到空名 → 400；改名到重复名 → 409。
	other := createProject(t, r, map[string]any{"name": "另一个"})
	path := "/api/projects/" + strconv.FormatInt(other.ID, 10)
	w = doJSON(t, r, http.MethodPatch, path, map[string]any{"version": 0, "name": ""})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("patch empty name: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}
	w = doJSON(t, r, http.MethodPatch, path, map[string]any{"version": 0, "name": "唯一"})
	if w.Code != http.StatusConflict {
		t.Fatalf("patch duplicate name: code=%d, want 409; body=%s", w.Code, w.Body.String())
	}
}
