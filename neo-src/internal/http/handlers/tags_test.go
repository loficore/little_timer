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

// setupTagsRouter 注册 /api/tags* 路由并挂 ConflictGuard。
func setupTagsRouter(t *testing.T, a *app.App) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("app", a)
		c.Next()
	})
	r.Use(middleware.RequireVersionForMutation())

	r.GET("/api/tags", TagList)
	r.POST("/api/tags", TagCreate)
	r.DELETE("/api/tags/:id", TagDelete)

	testRouterApp = a
	t.Cleanup(func() { testRouterApp = nil })
	return r
}

// TestTagHTTPCRUD：HTTP 层创建→列表→校验错误→版本闸门→删除。
func TestTagHTTPCRUD(t *testing.T) {
	a := newTestApp(t)
	r := setupTagsRouter(t, a)

	// 创建：仅 body version=0（无 If-Match）通过闸门。
	w := doJSONNoIfMatch(t, r, http.MethodPost, "/api/tags", map[string]any{
		"name": "工作", "color": "#112233", "version": 0,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create: code=%d body=%s", w.Code, w.Body.String())
	}
	var created TagDTO
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal tag: %v", err)
	}
	if created.ID == 0 || created.Name != "工作" || created.Color != "#112233" || created.Version != 0 {
		t.Fatalf("created=%+v", created)
	}

	// 默认颜色。
	w = doJSON(t, r, http.MethodPost, "/api/tags", map[string]any{"name": "默认"})
	if w.Code != http.StatusOK {
		t.Fatalf("create default: code=%d body=%s", w.Code, w.Body.String())
	}
	var def TagDTO
	_ = json.Unmarshal(w.Body.Bytes(), &def)
	if def.Color != "#64748b" {
		t.Fatalf("default color=%q, want #64748b", def.Color)
	}

	// 列表。
	w = doJSON(t, r, http.MethodGet, "/api/tags", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list: code=%d body=%s", w.Code, w.Body.String())
	}
	var list []TagDTO
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("len(list)=%d, want 2: %+v", len(list), list)
	}

	// 重名（大小写不敏感）→ 400 tag_name_taken。
	w = doJSON(t, r, http.MethodPost, "/api/tags", map[string]any{"name": "工作"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("duplicate: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}
	var errResp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil || errResp.Code != "tag_name_taken" {
		t.Fatalf("duplicate body=%s, want code tag_name_taken", w.Body.String())
	}

	// 空名 → 400 invalid_tag。
	w = doJSON(t, r, http.MethodPost, "/api/tags", map[string]any{"name": "  "})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty name: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil || errResp.Code != "invalid_tag" {
		t.Fatalf("empty name body=%s, want code invalid_tag", w.Body.String())
	}

	path := "/api/tags/" + strconv.FormatInt(created.ID, 10)

	// 过期 version 删除 → 409 version_conflict。
	w = doJSONNoIfMatch(t, r, http.MethodDelete, path, map[string]any{"version": 99})
	if w.Code != http.StatusConflict {
		t.Fatalf("stale delete: code=%d, want 409; body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil || errResp.Code != "version_conflict" {
		t.Fatalf("stale delete body=%s, want code version_conflict", w.Body.String())
	}

	// 删除（doJSON 自动注入当前 version 0）→ {success:true}。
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

	w = doJSON(t, r, http.MethodGet, "/api/tags", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 1 || list[0].ID != def.ID {
		t.Fatalf("list after delete=%+v, want only id=%d", list, def.ID)
	}
}
