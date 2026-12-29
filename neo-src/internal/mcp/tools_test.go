package mcp_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	lt_http "little-timer/internal/http"
	httpapp "little-timer/internal/http/app"
)

// newTestSession 构建带真实 SQLite 的 App，并通过 /mcp（带鉴权）连接一个 MCP 会话。
func newTestSession(t *testing.T) (*httpapp.App, *sdk.ClientSession) {
	t.Helper()
	a := newTestApp(t)
	token := enableAuth(t, a)

	gin.SetMode(gin.TestMode)
	srv := httptest.NewServer(lt_http.NewRouter(a, "*"))
	t.Cleanup(srv.Close)
	return a, connectMCP(t, srv.URL+"/mcp", token)
}

// callTool 调用 MCP 工具并断言协议层没有错误（业务错误由 res.IsError 表示）。
func callTool(t *testing.T, session *sdk.ClientSession, name string, args map[string]any) *sdk.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	return res
}

// toolErrorCode 从 tool error 结果中解出结构化错误码。
func toolErrorCode(t *testing.T, res *sdk.CallToolResult) string {
	t.Helper()
	if !res.IsError {
		t.Fatalf("expected tool error, got non-error result")
	}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	decodeStructured(t, res, &env)
	return env.Error.Code
}

func TestMCPProjectsAndTagsTools(t *testing.T) {
	_, session := newTestSession(t)

	// --- 项目：create → list → update(改名+归档) → list 过滤 → delete ---
	createRes := callTool(t, session, "project_create", map[string]any{
		"name":  "工作",
		"color": "#ff0000",
	})
	if createRes.IsError {
		t.Fatalf("project_create returned tool error: %+v", createRes.Content)
	}
	var created struct {
		Project struct {
			ID      int64  `json:"id"`
			Name    string `json:"name"`
			Color   string `json:"color"`
			Version int64  `json:"version"`
		} `json:"project"`
	}
	decodeStructured(t, createRes, &created)
	if created.Project.ID == 0 || created.Project.Name != "工作" || created.Project.Color != "#ff0000" {
		t.Fatalf("unexpected project_create output: %+v", created)
	}

	listRes := callTool(t, session, "project_list", map[string]any{})
	if listRes.IsError {
		t.Fatalf("project_list returned tool error: %+v", listRes.Content)
	}
	var listed struct {
		Projects []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"projects"`
	}
	decodeStructured(t, listRes, &listed)
	if len(listed.Projects) != 1 || listed.Projects[0].ID != created.Project.ID {
		t.Fatalf("project_list = %+v, want the created project", listed.Projects)
	}

	updateRes := callTool(t, session, "project_update", map[string]any{
		"id":       created.Project.ID,
		"version":  created.Project.Version,
		"name":     "工作2",
		"archived": true,
	})
	if updateRes.IsError {
		t.Fatalf("project_update returned tool error: %+v", updateRes.Content)
	}
	var updated struct {
		Project struct {
			ID         int64   `json:"id"`
			Name       string  `json:"name"`
			ArchivedAt *string `json:"archived_at"`
			Version    int64   `json:"version"`
		} `json:"project"`
	}
	decodeStructured(t, updateRes, &updated)
	if updated.Project.Name != "工作2" || updated.Project.ArchivedAt == nil || updated.Project.Version <= created.Project.Version {
		t.Fatalf("unexpected project_update output: %+v", updated)
	}

	// 默认列表隐藏归档项目；include_archived=true 可见。
	defaultList := callTool(t, session, "project_list", map[string]any{})
	decodeStructured(t, defaultList, &listed)
	if len(listed.Projects) != 0 {
		t.Fatalf("default project_list = %+v, want archived project hidden", listed.Projects)
	}
	allList := callTool(t, session, "project_list", map[string]any{"include_archived": true})
	decodeStructured(t, allList, &listed)
	if len(listed.Projects) != 1 || listed.Projects[0].Name != "工作2" {
		t.Fatalf("include_archived project_list = %+v, want archived project", listed.Projects)
	}

	deleteRes := callTool(t, session, "project_delete", map[string]any{
		"id":      updated.Project.ID,
		"version": updated.Project.Version,
	})
	if deleteRes.IsError {
		t.Fatalf("project_delete returned tool error: %+v", deleteRes.Content)
	}
	var deleted struct {
		Deleted bool `json:"deleted"`
	}
	decodeStructured(t, deleteRes, &deleted)
	if !deleted.Deleted {
		t.Fatalf("project_delete deleted = false, want true")
	}

	// 过期 version 应触发乐观锁错误。
	staleRes := callTool(t, session, "project_delete", map[string]any{
		"id":      updated.Project.ID,
		"version": created.Project.Version,
	})
	if code := toolErrorCode(t, staleRes); code != "version_conflict" && code != "tasks.not_found" {
		t.Fatalf("stale project_delete error code = %q, want version_conflict", code)
	}

	// --- 标签：create → list → delete ---
	tagCreateRes := callTool(t, session, "tag_create", map[string]any{
		"name":  "紧急",
		"color": "#00ff00",
	})
	if tagCreateRes.IsError {
		t.Fatalf("tag_create returned tool error: %+v", tagCreateRes.Content)
	}
	var tagCreated struct {
		Tag struct {
			ID      int64  `json:"id"`
			Name    string `json:"name"`
			Color   string `json:"color"`
			Version int64  `json:"version"`
		} `json:"tag"`
	}
	decodeStructured(t, tagCreateRes, &tagCreated)
	if tagCreated.Tag.ID == 0 || tagCreated.Tag.Name != "紧急" {
		t.Fatalf("unexpected tag_create output: %+v", tagCreated)
	}

	tagListRes := callTool(t, session, "tag_list", map[string]any{})
	if tagListRes.IsError {
		t.Fatalf("tag_list returned tool error: %+v", tagListRes.Content)
	}
	var tagListed struct {
		Tags []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"tags"`
	}
	decodeStructured(t, tagListRes, &tagListed)
	if len(tagListed.Tags) != 1 || tagListed.Tags[0].ID != tagCreated.Tag.ID {
		t.Fatalf("tag_list = %+v, want the created tag", tagListed.Tags)
	}

	tagDeleteRes := callTool(t, session, "tag_delete", map[string]any{
		"id":      tagCreated.Tag.ID,
		"version": tagCreated.Tag.Version,
	})
	if tagDeleteRes.IsError {
		t.Fatalf("tag_delete returned tool error: %+v", tagDeleteRes.Content)
	}
	decodeStructured(t, tagDeleteRes, &deleted)
	if !deleted.Deleted {
		t.Fatalf("tag_delete deleted = false, want true")
	}
	tagListRes = callTool(t, session, "tag_list", map[string]any{})
	decodeStructured(t, tagListRes, &tagListed)
	if len(tagListed.Tags) != 0 {
		t.Fatalf("tag_list after delete = %+v, want empty", tagListed.Tags)
	}

	// --- task_import：Markdown 导入自动建项目/标签/任务 ---
	importRes := callTool(t, session, "task_import", map[string]any{
		"format": "markdown",
		"data":   "- [ ] 导入任务 #导入标签 @project:导入项目",
	})
	if importRes.IsError {
		t.Fatalf("task_import returned tool error: %+v", importRes.Content)
	}
	var imported struct {
		CreatedTasks    int `json:"created_tasks"`
		CreatedProjects int `json:"created_projects"`
		CreatedTags     int `json:"created_tags"`
		Errors          []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	decodeStructured(t, importRes, &imported)
	if imported.CreatedTasks != 1 || imported.CreatedProjects != 1 || imported.CreatedTags != 1 || len(imported.Errors) != 0 {
		t.Fatalf("unexpected task_import output: %+v", imported)
	}
}

func TestMCPTimerStartWithTask(t *testing.T) {
	a, session := newTestSession(t)

	createRes := callTool(t, session, "task_create", map[string]any{"title": "focus target"})
	if createRes.IsError {
		t.Fatalf("task_create returned tool error: %+v", createRes.Content)
	}
	var taskCreated struct {
		Task struct {
			ID int64 `json:"id"`
		} `json:"task"`
	}
	decodeStructured(t, createRes, &taskCreated)
	taskID := taskCreated.Task.ID
	if taskID == 0 {
		t.Fatalf("task_create returned no id")
	}

	startRes := callTool(t, session, "timer_start", map[string]any{
		"task_id": taskID,
		"mode":    "stopwatch",
	})
	if startRes.IsError {
		t.Fatalf("timer_start returned tool error: %+v", startRes.Content)
	}
	var started struct {
		Status    string `json:"status"`
		SessionID int64  `json:"session_id"`
	}
	decodeStructured(t, startRes, &started)
	if started.Status != "started" || started.SessionID == 0 {
		t.Fatalf("unexpected timer_start output: %+v", started)
	}

	// 断言 timer_sessions 行确实持久化了 task_id。
	var sessionTaskID sql.NullInt64
	if err := a.SQLite.DB().QueryRow(
		`SELECT task_id FROM timer_sessions WHERE id = ?;`, started.SessionID,
	).Scan(&sessionTaskID); err != nil {
		t.Fatalf("query timer_sessions: %v", err)
	}
	if !sessionTaskID.Valid || sessionTaskID.Int64 != taskID {
		t.Fatalf("timer_sessions.task_id = %+v, want %d", sessionTaskID, taskID)
	}

	// timer_state 反映当前会话。
	stateRes := callTool(t, session, "timer_state", map[string]any{})
	if stateRes.IsError {
		t.Fatalf("timer_state returned tool error: %+v", stateRes.Content)
	}
	var state struct {
		SessionID  *int64 `json:"session_id"`
		Mode       string `json:"mode"`
		IsRunning  bool   `json:"is_running"`
		IsPaused   bool   `json:"is_paused"`
		IsFinished bool   `json:"is_finished"`
	}
	decodeStructured(t, stateRes, &state)
	if state.SessionID == nil || *state.SessionID != started.SessionID {
		t.Fatalf("timer_state session_id = %v, want %d", state.SessionID, started.SessionID)
	}
	if !state.IsRunning || state.IsPaused || state.Mode == "" {
		t.Fatalf("unexpected timer_state after start: %+v", state)
	}

	// pause → state 为暂停态。
	pauseRes := callTool(t, session, "timer_pause", map[string]any{})
	if pauseRes.IsError {
		t.Fatalf("timer_pause returned tool error: %+v", pauseRes.Content)
	}
	var action struct {
		Status string `json:"status"`
	}
	decodeStructured(t, pauseRes, &action)
	if action.Status != "paused" {
		t.Fatalf("timer_pause status = %q, want paused", action.Status)
	}
	stateRes = callTool(t, session, "timer_state", map[string]any{})
	decodeStructured(t, stateRes, &state)
	if state.IsRunning || !state.IsPaused {
		t.Fatalf("unexpected timer_state after pause: %+v", state)
	}

	// resume 恢复同一 session。
	resumeRes := callTool(t, session, "timer_resume", map[string]any{})
	if resumeRes.IsError {
		t.Fatalf("timer_resume returned tool error: %+v", resumeRes.Content)
	}
	decodeStructured(t, resumeRes, &started)
	if started.Status != "started" || started.SessionID == 0 {
		t.Fatalf("unexpected timer_resume output: %+v", started)
	}

	// finish → 结束会话。
	finishRes := callTool(t, session, "timer_finish", map[string]any{})
	if finishRes.IsError {
		t.Fatalf("timer_finish returned tool error: %+v", finishRes.Content)
	}
	var finished struct {
		Status         string `json:"status"`
		ElapsedSeconds int64  `json:"elapsed_seconds"`
	}
	decodeStructured(t, finishRes, &finished)
	if finished.Status != "finished" {
		t.Fatalf("timer_finish status = %q, want finished", finished.Status)
	}

	// reset → 复位。
	resetRes := callTool(t, session, "timer_reset", map[string]any{})
	if resetRes.IsError {
		t.Fatalf("timer_reset returned tool error: %+v", resetRes.Content)
	}
	decodeStructured(t, resetRes, &action)
	if action.Status != "reset" {
		t.Fatalf("timer_reset status = %q, want reset", action.Status)
	}

	// 不存在的 task_id 应被拒绝（与 HTTP 相同校验）。
	badTaskID := int64(99999)
	badRes := callTool(t, session, "timer_start", map[string]any{"task_id": badTaskID})
	if code := toolErrorCode(t, badRes); code != "tasks.not_found" {
		t.Fatalf("timer_start with missing task error code = %q, want tasks.not_found", code)
	}
}

// TestMCPTimerStateConcurrentLoad 并发调用 timer_state：内存 session 指针为 nil
// 时会触发 Progress() → LoadProgress() 写入 App 指针字段，必须持写锁避免数据竞争。
// 每个 MCP 会话内的请求串行处理，因此开多个会话同时打到同一 App。
func TestMCPTimerStateConcurrentLoad(t *testing.T) {
	a := newTestApp(t)
	token := enableAuth(t, a)
	sessionID, err := a.SQLite.Timers().CreateTimerSession(nil, nil, "stopwatch", 1500, 0, 0)
	if err != nil {
		t.Fatalf("create timer session: %v", err)
	}

	gin.SetMode(gin.TestMode)
	srv := httptest.NewServer(lt_http.NewRouter(a, "*"))
	t.Cleanup(srv.Close)

	const workers = 6
	sessions := make([]*sdk.ClientSession, 0, workers)
	for i := 0; i < workers; i++ {
		sessions = append(sessions, connectMCP(t, srv.URL+"/mcp", token))
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for _, session := range sessions {
		wg.Add(1)
		go func(session *sdk.ClientSession) {
			defer wg.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			res, err := session.CallTool(ctx, &sdk.CallToolParams{
				Name:      "timer_state",
				Arguments: map[string]any{},
			})
			if err != nil {
				errs <- err
				return
			}
			if res.IsError {
				errs <- fmt.Errorf("timer_state returned tool error: %+v", res.Content)
				return
			}
			b, err := json.Marshal(res.StructuredContent)
			if err != nil {
				errs <- err
				return
			}
			var out struct {
				SessionID *int64 `json:"session_id"`
			}
			if err := json.Unmarshal(b, &out); err != nil {
				errs <- err
				return
			}
			if out.SessionID == nil || *out.SessionID != sessionID {
				errs <- fmt.Errorf("session_id = %v, want %d", out.SessionID, sessionID)
			}
		}(session)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent timer_state: %v", err)
	}
}

func TestMCPTaskUpdateNullableFieldsAndSource(t *testing.T) {
	_, session := newTestSession(t)

	projectRes := callTool(t, session, "project_create", map[string]any{"name": "p"})
	if projectRes.IsError {
		t.Fatalf("project_create returned tool error: %+v", projectRes.Content)
	}
	var projectCreated struct {
		Project struct {
			ID int64 `json:"id"`
		} `json:"project"`
	}
	decodeStructured(t, projectRes, &projectCreated)

	// task_create 的 source 标记应为 mcp。
	createRes := callTool(t, session, "task_create", map[string]any{
		"title":            "nullable fields",
		"due_date":         "2026-12-31",
		"project_id":       projectCreated.Project.ID,
		"recurrence_rule":  "FREQ=DAILY",
		"recurrence_until": "2027-01-31",
	})
	if createRes.IsError {
		t.Fatalf("task_create returned tool error: %+v", createRes.Content)
	}
	var created struct {
		Task struct {
			ID              int64   `json:"id"`
			Version         int64   `json:"version"`
			Source          string  `json:"source"`
			DueDate         *string `json:"due_date"`
			ProjectID       *int64  `json:"project_id"`
			RecurrenceUntil *string `json:"recurrence_until"`
		} `json:"task"`
	}
	decodeStructured(t, createRes, &created)
	if created.Task.Source != "mcp" {
		t.Fatalf("task_create source = %q, want mcp", created.Task.Source)
	}
	if created.Task.ID == 0 {
		t.Fatalf("task_create returned no id")
	}

	// tools/list 的 schema 仍可正常生成且包含可空字段。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	listed, err := session.ListTools(ctx, &sdk.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var updateSchema string
	for _, tool := range listed.Tools {
		if tool.Name == "task_update" {
			b, merr := json.Marshal(tool.InputSchema)
			if merr != nil {
				t.Fatalf("marshal task_update schema: %v", merr)
			}
			updateSchema = string(b)
		}
	}
	for _, field := range []string{"due_date", "project_id", "recurrence_until"} {
		if !strings.Contains(updateSchema, `"`+field+`"`) {
			t.Fatalf("task_update schema missing %s: %s", field, updateSchema)
		}
	}

	// 显式 null 清空 nullable 字段。
	nullRes := callTool(t, session, "task_update", map[string]any{
		"id":               created.Task.ID,
		"version":          created.Task.Version,
		"due_date":         nil,
		"project_id":       nil,
		"recurrence_until": nil,
	})
	if nullRes.IsError {
		t.Fatalf("task_update null returned tool error: %+v", nullRes.Content)
	}
	var cleared struct {
		Task struct {
			ID              int64   `json:"id"`
			Version         int64   `json:"version"`
			DueDate         *string `json:"due_date"`
			ProjectID       *int64  `json:"project_id"`
			RecurrenceUntil *string `json:"recurrence_until"`
		} `json:"task"`
	}
	decodeStructured(t, nullRes, &cleared)
	if cleared.Task.DueDate != nil || cleared.Task.ProjectID != nil || cleared.Task.RecurrenceUntil != nil {
		t.Fatalf("explicit null did not clear fields: %+v", cleared.Task)
	}

	// 缺字段保持原值不变：先写回 due_date，再只更新标题。
	setRes := callTool(t, session, "task_update", map[string]any{
		"id":       cleared.Task.ID,
		"version":  cleared.Task.Version,
		"due_date": "2027-02-01",
	})
	if setRes.IsError {
		t.Fatalf("task_update set due_date returned tool error: %+v", setRes.Content)
	}
	var setOut struct {
		Task struct {
			ID      int64   `json:"id"`
			Version int64   `json:"version"`
			DueDate *string `json:"due_date"`
		} `json:"task"`
	}
	decodeStructured(t, setRes, &setOut)
	if setOut.Task.DueDate == nil || *setOut.Task.DueDate != "2027-02-01" {
		t.Fatalf("due_date after set = %v, want 2027-02-01", setOut.Task.DueDate)
	}

	omitRes := callTool(t, session, "task_update", map[string]any{
		"id":      setOut.Task.ID,
		"version": setOut.Task.Version,
		"title":   "renamed",
	})
	if omitRes.IsError {
		t.Fatalf("task_update omitted fields returned tool error: %+v", omitRes.Content)
	}
	var omitted struct {
		Task struct {
			Title   string  `json:"title"`
			DueDate *string `json:"due_date"`
		} `json:"task"`
	}
	decodeStructured(t, omitRes, &omitted)
	if omitted.Task.Title != "renamed" {
		t.Fatalf("title = %q, want renamed", omitted.Task.Title)
	}
	if omitted.Task.DueDate == nil || *omitted.Task.DueDate != "2027-02-01" {
		t.Fatalf("omitted due_date changed to %v, want 2027-02-01", omitted.Task.DueDate)
	}
}

func TestMCPStatsTools(t *testing.T) {
	a, session := newTestSession(t)

	// 建一条任务并完成。
	createRes := callTool(t, session, "task_create", map[string]any{"title": "done task"})
	if createRes.IsError {
		t.Fatalf("task_create returned tool error: %+v", createRes.Content)
	}
	var created struct {
		Task struct {
			ID      int64 `json:"id"`
			Version int64 `json:"version"`
		} `json:"task"`
	}
	decodeStructured(t, createRes, &created)
	taskID := created.Task.ID

	completeRes := callTool(t, session, "task_complete", map[string]any{
		"id":      taskID,
		"version": created.Task.Version,
	})
	if completeRes.IsError {
		t.Fatalf("task_complete returned tool error: %+v", completeRes.Content)
	}

	// 待办统计：宽日期范围应覆盖今天创建/完成的任务。
	statsRes := callTool(t, session, "stats_tasks", map[string]any{
		"from": "2020-01-01",
		"to":   "2030-01-01",
	})
	if statsRes.IsError {
		t.Fatalf("stats_tasks returned tool error: %+v", statsRes.Content)
	}
	var taskStats struct {
		Created   int `json:"created"`
		Completed int `json:"completed"`
	}
	decodeStructured(t, statsRes, &taskStats)
	if taskStats.Created != 1 || taskStats.Completed != 1 {
		t.Fatalf("stats_tasks = %+v, want created=1 completed=1", taskStats)
	}

	// 插入一条已结束、关联该任务的计时会话。
	now := time.Now().Unix()
	if _, err := a.SQLite.DB().Exec(
		`INSERT INTO timer_sessions (task_id, mode, started_at, updated_at, is_running, is_finished, is_paused, elapsed_seconds)
		 VALUES (?, 'stopwatch', ?, ?, 0, 1, 0, 600);`,
		taskID, now, now,
	); err != nil {
		t.Fatalf("insert timer session: %v", err)
	}

	focusRes := callTool(t, session, "stats_focus", map[string]any{
		"from":     "2020-01-01",
		"to":       "2030-01-01",
		"group_by": "task",
	})
	if focusRes.IsError {
		t.Fatalf("stats_focus returned tool error: %+v", focusRes.Content)
	}
	var focusStats struct {
		TotalSeconds int64 `json:"total_seconds"`
		Entries      []struct {
			Key     string `json:"key"`
			Label   string `json:"label"`
			Seconds int64  `json:"seconds"`
		} `json:"entries"`
	}
	decodeStructured(t, focusRes, &focusStats)
	if focusStats.TotalSeconds != 600 || len(focusStats.Entries) != 1 {
		t.Fatalf("stats_focus = %+v, want total 600 with one entry", focusStats)
	}
	entry := focusStats.Entries[0]
	if entry.Key != strconv.FormatInt(taskID, 10) || entry.Label != "done task" || entry.Seconds != 600 {
		t.Fatalf("stats_focus entry = %+v, want task %d 'done task' 600s", entry, taskID)
	}

	// group_by=day。
	dayRes := callTool(t, session, "stats_focus", map[string]any{
		"from":     "2020-01-01",
		"to":       "2030-01-01",
		"group_by": "day",
	})
	if dayRes.IsError {
		t.Fatalf("stats_focus day returned tool error: %+v", dayRes.Content)
	}
	decodeStructured(t, dayRes, &focusStats)
	if focusStats.TotalSeconds != 600 || len(focusStats.Entries) != 1 || len(focusStats.Entries[0].Key) != 10 {
		t.Fatalf("stats_focus day = %+v, want one YYYY-MM-DD entry", focusStats)
	}

	// 非法 group_by → 结构化错误。
	badGroupRes := callTool(t, session, "stats_focus", map[string]any{"group_by": "week"})
	if code := toolErrorCode(t, badGroupRes); code != "invalid_group_by" {
		t.Fatalf("invalid group_by error code = %q, want invalid_group_by", code)
	}

	// 非法日期范围 → 结构化错误。
	badRangeRes := callTool(t, session, "stats_tasks", map[string]any{
		"from": "2026-02-01",
		"to":   "2026-01-01",
	})
	if code := toolErrorCode(t, badRangeRes); code != "invalid_date_range" {
		t.Fatalf("invalid date range error code = %q, want invalid_date_range", code)
	}
}

func TestMCPSchedulePreview(t *testing.T) {
	a, session := newTestSession(t)

	createRes := callTool(t, session, "task_create", map[string]any{
		"title":             "sched task",
		"estimated_minutes": 30,
		"priority_score":    5,
		"urgency_score":     3,
		"energy_required":   2,
		"context_tag":       "general",
	})
	if createRes.IsError {
		t.Fatalf("task_create returned tool error: %+v", createRes.Content)
	}
	var created struct {
		Task struct {
			ID      int64 `json:"id"`
			Version int64 `json:"version"`
		} `json:"task"`
	}
	decodeStructured(t, createRes, &created)
	taskID := created.Task.ID

	const date = "2026-10-05"
	previewRes := callTool(t, session, "schedule_preview", map[string]any{"date": date})
	if previewRes.IsError {
		t.Fatalf("schedule_preview returned tool error: %+v", previewRes.Content)
	}
	var plan struct {
		Date       string `json:"Date"`
		Placements []struct {
			TaskID         int64  `json:"TaskID"`
			ScheduledStart int64  `json:"ScheduledStart"`
			ScheduledEnd   int64  `json:"ScheduledEnd"`
			Reason         string `json:"Reason"`
		} `json:"Placements"`
		Unscheduled []int64  `json:"Unscheduled"`
		Warnings    []string `json:"Warnings"`
	}
	decodeStructured(t, previewRes, &plan)
	if plan.Date != date {
		t.Fatalf("plan date = %q, want %q", plan.Date, date)
	}
	if len(plan.Placements) != 1 || plan.Placements[0].TaskID != taskID {
		t.Fatalf("plan placements = %+v, want one placement for task %d", plan.Placements, taskID)
	}
	if plan.Placements[0].ScheduledEnd <= plan.Placements[0].ScheduledStart {
		t.Fatalf("invalid placement interval: %+v", plan.Placements[0])
	}

	// preview 不落库。
	var scheduledStart sql.NullInt64
	if err := a.SQLite.DB().QueryRow(
		`SELECT scheduled_start FROM tasks WHERE id = ?;`, taskID,
	).Scan(&scheduledStart); err != nil {
		t.Fatalf("scan scheduled_start: %v", err)
	}
	if scheduledStart.Valid {
		t.Fatalf("schedule_preview wrote scheduled_start=%d, want NULL", scheduledStart.Int64)
	}

	// schedule_apply 落库。
	applyRes := callTool(t, session, "schedule_apply", map[string]any{
		"placements": []map[string]any{{
			"task_id":         taskID,
			"scheduled_start": plan.Placements[0].ScheduledStart,
			"scheduled_end":   plan.Placements[0].ScheduledEnd,
			"version":         created.Task.Version,
		}},
	})
	if applyRes.IsError {
		t.Fatalf("schedule_apply returned tool error: %+v", applyRes.Content)
	}
	var applied struct {
		Applied int `json:"applied"`
	}
	decodeStructured(t, applyRes, &applied)
	if applied.Applied != 1 {
		t.Fatalf("schedule_apply applied = %d, want 1", applied.Applied)
	}
	if err := a.SQLite.DB().QueryRow(
		`SELECT scheduled_start FROM tasks WHERE id = ?;`, taskID,
	).Scan(&scheduledStart); err != nil {
		t.Fatalf("scan scheduled_start after apply: %v", err)
	}
	if !scheduledStart.Valid || scheduledStart.Int64 != plan.Placements[0].ScheduledStart {
		t.Fatalf("scheduled_start = %+v, want %d", scheduledStart, plan.Placements[0].ScheduledStart)
	}

	// 空 date → 结构化错误。
	badRes := callTool(t, session, "schedule_preview", map[string]any{"date": ""})
	if code := toolErrorCode(t, badRes); code != "invalid_date" {
		t.Fatalf("schedule_preview empty date error code = %q, want invalid_date", code)
	}
}
