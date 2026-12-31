// Package handlers —— 共享测试 helper(乐观锁 plumbing)。
package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"little-timer/internal/http/app"
)

// testRouterApp 由测试 router 记录,供 doJSON 根据路径查 task 当前
// version 用。测试串行执行,单包内不并发访问这个变量即可。
var testRouterApp *app.App

// doJSON 发请求并返回 recorder。
//
// 与生产对齐:所有 mutation 必带 version(ConflictGuard)。乐观锁 plumbing
// 让 handler 用 middleware.GetVersion(c);为避免每条用例手动跟踪
// 每次 mutation 后的 version,这里从 /api/tasks/{id}* 路径解析 task ID,
// 查 DB 拿当前 server 端 version 作为 If-Match;其余路径回退 "0"。
func doJSON(t *testing.T, r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", currentVersionForPath(method, path))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// currentVersionForPath 读 path 中 task ID 对应的当前 DB version。
// 读方法(GET/HEAD/OPTIONS)中间件放行,不需要版本,返 "0"。
//
// 子任务路径 `/api/tasks/:id/subtasks/:sub_id` 的乐观锁 version 是
// **子任务**自身的 version(子任务也是 tasks 行,与顶层 task 同源)。
// 顶层 task 的 version 不动 → 不能用它作 If-Match,否则第一次 PATCH 后
// 后续 PATCH 永远 409(GetTaskVersion(taskID) 一直=0)。
func currentVersionForPath(method, path string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return "0"
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) >= 3 && parts[0] == "api" && parts[1] == "tasks" {
		if testRouterApp == nil || testRouterApp.SQLite == nil {
			return "0"
		}
		// 子任务路径:/api/tasks/{task_id}/subtasks/{sub_id}
		if len(parts) >= 5 && parts[3] == "subtasks" {
			subID, err := strconv.ParseInt(parts[4], 10, 64)
			if err != nil {
				return "0"
			}
			v, err := testRouterApp.SQLite.Tasks().GetTaskVersion(subID)
			if err != nil {
				return "0"
			}
			return strconv.FormatInt(v, 10)
		}
		// 顶层 task 路径:/api/tasks/{id}[/scores]
		id, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			return "0"
		}
		v, err := testRouterApp.SQLite.Tasks().GetTaskVersion(id)
		if err != nil {
			return "0"
		}
		return strconv.FormatInt(v, 10)
	}
	if len(parts) >= 3 && parts[0] == "api" && parts[1] == "projects" {
		if testRouterApp == nil || testRouterApp.SQLite == nil {
			return "0"
		}
		id, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			return "0"
		}
		v, err := testRouterApp.SQLite.Tasks().GetProjectVersion(id)
		if err != nil {
			return "0"
		}
		return strconv.FormatInt(v, 10)
	}
	if len(parts) >= 3 && parts[0] == "api" && parts[1] == "tags" {
		if testRouterApp == nil || testRouterApp.SQLite == nil {
			return "0"
		}
		id, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			return "0"
		}
		v, err := testRouterApp.SQLite.Tasks().GetTagVersion(id)
		if err != nil {
			return "0"
		}
		return strconv.FormatInt(v, 10)
	}
	return "0"
}
