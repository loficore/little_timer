package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func decodeTaskList(t *testing.T, body []byte) []TaskDTO {
	t.Helper()
	var list []TaskDTO
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode task list: %v (%s)", err, string(body))
	}
	return list
}

// TestTaskListQueryPassthrough GET /api/tasks 的筛选参数透传到用例层，
// 且返回 DTO 带 project/tags。
func TestTaskListQueryPassthrough(t *testing.T) {
	a := newTestApp(t)
	r := setupTasksRouter(t, a)

	pID, err := a.SQLite.Tasks().CreateProject("工作", "#112233", 0)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	// t1：项目 + 标签 + 截止 + 排期
	body1 := map[string]any{
		"title":           "Alpha needle",
		"project_id":      pID,
		"tags":            []string{"urgent"},
		"due_date":        "2026-01-05",
		"scheduled_start": 1000,
		"scheduled_end":   1600,
	}
	w := doJSON(t, r, http.MethodPost, "/api/tasks", body1)
	if w.Code != http.StatusOK {
		t.Fatalf("create t1: code=%d body=%s", w.Code, w.Body.String())
	}
	var t1 TaskDTO
	if err := json.Unmarshal(w.Body.Bytes(), &t1); err != nil {
		t.Fatalf("decode t1: %v", err)
	}

	// t2：其他项目，被 t1 阻塞，之后归档
	w = doJSON(t, r, http.MethodPost, "/api/tasks", map[string]any{
		"title":      "Blocked task",
		"blocked_by": []int64{t1.ID},
		"due_date":   "2026-01-20",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create t2: code=%d body=%s", w.Code, w.Body.String())
	}
	var t2 TaskDTO
	_ = json.Unmarshal(w.Body.Bytes(), &t2)

	// t3：归档任务
	w = doJSON(t, r, http.MethodPost, "/api/tasks", map[string]any{"title": "Archived task"})
	if w.Code != http.StatusOK {
		t.Fatalf("create t3: code=%d body=%s", w.Code, w.Body.String())
	}
	var t3 TaskDTO
	_ = json.Unmarshal(w.Body.Bytes(), &t3)
	w = doJSON(t, r, http.MethodPatch, "/api/tasks/"+strconv.FormatInt(t3.ID, 10),
		map[string]any{"status": "archived"})
	if w.Code != http.StatusOK {
		t.Fatalf("archive t3: code=%d body=%s", w.Code, w.Body.String())
	}

	getList := func(query string) []TaskDTO {
		t.Helper()
		w := doJSON(t, r, http.MethodGet, "/api/tasks?"+query, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: code=%d body=%s", query, w.Code, w.Body.String())
		}
		return decodeTaskList(t, w.Body.Bytes())
	}
	containsID := func(list []TaskDTO, id int64) bool {
		for _, it := range list {
			if it.ID == id {
				return true
			}
		}
		return false
	}

	// project_id + 返回 DTO 带 project/tags
	list := getList("project_id=" + strconv.FormatInt(pID, 10))
	if len(list) != 1 || list[0].ID != t1.ID {
		t.Fatalf("project_id filter list=%+v, want [%d]", list, t1.ID)
	}
	if list[0].Project == nil || list[0].Project.ID != pID || list[0].Project.Name != "工作" {
		t.Errorf("DTO project=%+v, want id=%d name=工作", list[0].Project, pID)
	}
	if len(list[0].Tags) != 1 || list[0].Tags[0].Name != "urgent" {
		t.Errorf("DTO tags=%+v, want [urgent]", list[0].Tags)
	}
	if list[0].ProjectID == nil || *list[0].ProjectID != pID {
		t.Errorf("DTO project_id=%v, want %d", list[0].ProjectID, pID)
	}

	// tag
	list = getList("tag=urgent")
	if len(list) != 1 || list[0].ID != t1.ID {
		t.Fatalf("tag filter list=%+v, want [%d]", list, t1.ID)
	}
	// q
	list = getList("q=" + url.QueryEscape("NEEDLE"))
	if len(list) != 1 || list[0].ID != t1.ID {
		t.Fatalf("q filter list=%+v, want [%d]", list, t1.ID)
	}
	// due_from / due_to
	list = getList("due_from=2026-01-10&due_to=2026-01-31")
	if len(list) != 1 || list[0].ID != t2.ID {
		t.Fatalf("due range filter list=%+v, want [%d]", list, t2.ID)
	}
	// scheduled_from / scheduled_to
	list = getList("scheduled_from=900&scheduled_to=1200")
	if len(list) != 1 || list[0].ID != t1.ID {
		t.Fatalf("scheduled range filter list=%+v, want [%d]", list, t1.ID)
	}
	// blocked=true
	list = getList("blocked=true")
	if len(list) != 1 || list[0].ID != t2.ID {
		t.Fatalf("blocked filter list=%+v, want [%d]", list, t2.ID)
	}
	// include_archived
	if containsID(getList(""), t3.ID) {
		t.Fatalf("默认列表不应包含 archived 任务")
	}
	if !containsID(getList("include_archived=true"), t3.ID) {
		t.Fatalf("include_archived=true 应包含 archived 任务")
	}
	// limit/offset
	page := getList("limit=1&offset=1")
	if len(page) != 1 {
		t.Fatalf("limit/offset len=%d, want 1", len(page))
	}

	// 非法参数 → 400
	for _, q := range []string{"project_id=abc", "parent_id=abc", "scheduled_from=abc", "blocked=maybe"} {
		w := doJSON(t, r, http.MethodGet, "/api/tasks?"+q, nil)
		if w.Code != http.StatusBadRequest {
			t.Errorf("GET %s code=%d, want 400", q, w.Code)
		}
	}
}

// TestTaskPatch_409AndErrors PATCH 乐观锁 409、自依赖 400 blocked_by_cycle、
// 越界评分 400 scores_out_of_range。
func TestTaskPatch_409AndErrors(t *testing.T) {
	a := newTestApp(t)
	r := setupTasksRouter(t, a)
	taskID := createTask(t, r, "t")
	path := "/api/tasks/" + strconv.FormatInt(taskID, 10)

	// 第一次 PATCH（doJSON 注入当前 If-Match=1）成功 → version=2。
	w := doJSON(t, r, http.MethodPatch, path, map[string]any{"version": 0, "title": "first"})
	if w.Code != http.StatusOK {
		t.Fatalf("first patch: code=%d body=%s", w.Code, w.Body.String())
	}
	var updated TaskDTO
	_ = json.Unmarshal(w.Body.Bytes(), &updated)
	if updated.Version != 2 || updated.Title != "first" {
		t.Fatalf("updated=%+v, want title=first version=2", updated)
	}

	// 过期 version 0（不发 If-Match）→ 409 version_conflict。
	w = doJSONNoIfMatch(t, r, http.MethodPatch, path, map[string]any{"version": 0, "title": "stale"})
	if w.Code != http.StatusConflict {
		t.Fatalf("stale patch: code=%d, want 409; body=%s", w.Code, w.Body.String())
	}
	var conflict struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &conflict); err != nil || conflict.Code != "version_conflict" {
		t.Fatalf("conflict body=%s, want code version_conflict", w.Body.String())
	}

	// blocked_by 含自身 → 400 blocked_by_cycle。
	w = doJSON(t, r, http.MethodPatch, path, map[string]any{
		"blocked_by": []int64{taskID},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("self blocked_by: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}
	var errBody struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errBody); err != nil || errBody.Code != "blocked_by_cycle" {
		t.Fatalf("self blocked_by body=%s, want code blocked_by_cycle", w.Body.String())
	}

	// 越界评分 → 400 scores_out_of_range。
	w = doJSON(t, r, http.MethodPatch, path, map[string]any{"priority_score": 9})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("out of range: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errBody); err != nil || errBody.Code != "scores_out_of_range" {
		t.Fatalf("out of range body=%s, want code scores_out_of_range", w.Body.String())
	}
}

// TestTaskInvalidTagName POST/PATCH 超长标签名 → 400 invalid_tag，且不产生
// 部分写入（PATCH 的其它字段与 version 不变）。
func TestTaskInvalidTagName(t *testing.T) {
	a := newTestApp(t)
	r := setupTasksRouter(t, a)
	longName := strings.Repeat("t", 51)

	// POST 超长标签 → 400 invalid_tag，任务未创建。
	w := doJSON(t, r, http.MethodPost, "/api/tasks", map[string]any{
		"title": "bad", "tags": []string{longName},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("post long tag: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}
	var errBody struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errBody); err != nil || errBody.Code != "invalid_tag" {
		t.Fatalf("post long tag body=%s, want code invalid_tag", w.Body.String())
	}
	w = doJSON(t, r, http.MethodGet, "/api/tasks", nil)
	if list := decodeTaskList(t, w.Body.Bytes()); len(list) != 0 {
		t.Fatalf("rejected create left tasks: %+v", list)
	}

	// PATCH 超长标签 + 标题修改 → 400 invalid_tag，任务字段与 version 不变。
	taskID := createTask(t, r, "orig")
	path := "/api/tasks/" + strconv.FormatInt(taskID, 10)
	w = doJSON(t, r, http.MethodGet, path, nil)
	var before TaskDTO
	if err := json.Unmarshal(w.Body.Bytes(), &before); err != nil {
		t.Fatalf("decode before: %v", err)
	}
	w = doJSON(t, r, http.MethodPatch, path, map[string]any{
		"title": "changed",
		"tags":  []string{longName},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("patch long tag: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errBody); err != nil || errBody.Code != "invalid_tag" {
		t.Fatalf("patch long tag body=%s, want code invalid_tag", w.Body.String())
	}
	w = doJSON(t, r, http.MethodGet, path, nil)
	var after TaskDTO
	if err := json.Unmarshal(w.Body.Bytes(), &after); err != nil {
		t.Fatalf("decode after: %v", err)
	}
	if after.Title != "orig" || after.Version != before.Version {
		t.Fatalf("partial patch applied: before=%+v after=%+v", before, after)
	}
	if len(after.Tags) != 0 {
		t.Fatalf("after tags=%+v, want empty", after.Tags)
	}
}

// TestTaskCreateFullFieldsAndDTO POST 扩展字段落库并返回完整 DTO；返回的
// version 可直接用于后续 PATCH；缺 title / 越界评分 400。
func TestTaskCreateFullFieldsAndDTO(t *testing.T) {
	a := newTestApp(t)
	r := setupTasksRouter(t, a)

	pID, err := a.SQLite.Tasks().CreateProject("项目A", "#445566", 0)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	blockerID := createTask(t, r, "blocker")

	w := doJSON(t, r, http.MethodPost, "/api/tasks", map[string]any{
		"title":             "Full task",
		"notes":             "n",
		"project_id":        pID,
		"tags":              []string{"work"},
		"due_date":          "2026-03-01",
		"scheduled_start":   1000,
		"scheduled_end":     2000,
		"estimated_minutes": 45,
		"priority_score":    4,
		"urgency_score":     7,
		"energy_required":   2,
		"context_tag":       "编码",
		"blocked_by":        []int64{blockerID},
		"recurrence_rule":   "FREQ=DAILY",
		"recurrence_count":  2,
		"recurrence_until":  "2026-12-31",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create full: code=%d body=%s", w.Code, w.Body.String())
	}
	var dto TaskDTO
	if err := json.Unmarshal(w.Body.Bytes(), &dto); err != nil {
		t.Fatalf("decode dto: %v", err)
	}
	if dto.ID == 0 || dto.Title != "Full task" {
		t.Fatalf("dto=%+v", dto)
	}
	if dto.ProjectID == nil || *dto.ProjectID != pID || dto.Project == nil || dto.Project.Name != "项目A" {
		t.Errorf("dto project=%v / %+v", dto.ProjectID, dto.Project)
	}
	if len(dto.Tags) != 1 || dto.Tags[0].Name != "work" {
		t.Errorf("dto tags=%+v", dto.Tags)
	}
	if dto.PriorityScore != 4 || dto.UrgencyScore != 7 || dto.EnergyRequired != 2 {
		t.Errorf("dto scores=%d/%d/%d", dto.PriorityScore, dto.UrgencyScore, dto.EnergyRequired)
	}
	if dto.RecurrenceRule != "FREQ=DAILY" || dto.RecurrenceCount != 2 ||
		dto.RecurrenceUntil == nil || *dto.RecurrenceUntil != "2026-12-31" {
		t.Errorf("dto recurrence=%q/%d/%v", dto.RecurrenceRule, dto.RecurrenceCount, dto.RecurrenceUntil)
	}
	if len(dto.BlockedBy) != 1 || dto.BlockedBy[0] != blockerID {
		t.Errorf("dto blocked_by=%v", dto.BlockedBy)
	}
	if dto.NextTaskID != nil {
		t.Errorf("next_task_id=%v, want nil", dto.NextTaskID)
	}

	// 返回的 version 可直接用于后续 PATCH。
	path := "/api/tasks/" + strconv.FormatInt(dto.ID, 10)
	w = doJSONNoIfMatch(t, r, http.MethodPatch, path, map[string]any{
		"version": dto.Version,
		"title":   "Patched",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("patch with returned version %d: code=%d body=%s", dto.Version, w.Code, w.Body.String())
	}

	// 缺 title → 400。
	w = doJSON(t, r, http.MethodPost, "/api/tasks", map[string]any{"notes": "x"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing title: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}
	// 越界评分 → 400 scores_out_of_range。
	w = doJSON(t, r, http.MethodPost, "/api/tasks", map[string]any{
		"title": "x", "priority_score": 9,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad score: code=%d, want 400; body=%s", w.Code, w.Body.String())
	}
	var errBody struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errBody); err != nil || errBody.Code != "scores_out_of_range" {
		t.Fatalf("bad score body=%s, want scores_out_of_range", w.Body.String())
	}
}

// TestTaskCompleteBlocked_409AndForce PATCH status=done 被未完成 blocker 拦截
// → 409 {code:"task_blocked", blocked_by:[...]}；force:true 跳过检查完成。
func TestTaskCompleteBlocked_409AndForce(t *testing.T) {
	a := newTestApp(t)
	r := setupTasksRouter(t, a)
	blockerID := createTask(t, r, "blocker")

	w := doJSON(t, r, http.MethodPost, "/api/tasks", map[string]any{
		"title": "blocked", "blocked_by": []int64{blockerID},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create blocked: code=%d body=%s", w.Code, w.Body.String())
	}
	var task TaskDTO
	if err := json.Unmarshal(w.Body.Bytes(), &task); err != nil {
		t.Fatalf("decode: %v", err)
	}
	path := "/api/tasks/" + strconv.FormatInt(task.ID, 10)

	// 被阻塞 → 409，响应带 blocked_by。
	w = doJSON(t, r, http.MethodPatch, path, map[string]any{"status": "done"})
	if w.Code != http.StatusConflict {
		t.Fatalf("complete blocked: code=%d, want 409; body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Code      string  `json:"code"`
		Error     string  `json:"error"`
		BlockedBy []int64 `json:"blocked_by"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode 409 body: %v (%s)", err, w.Body.String())
	}
	if body.Code != "task_blocked" || len(body.BlockedBy) != 1 || body.BlockedBy[0] != blockerID {
		t.Fatalf("409 body=%+v, want code task_blocked blocked_by=[%d]", body, blockerID)
	}

	// force:true → 200 且 done。
	w = doJSON(t, r, http.MethodPatch, path, map[string]any{"status": "done", "force": true})
	if w.Code != http.StatusOK {
		t.Fatalf("force complete: code=%d body=%s", w.Code, w.Body.String())
	}
	var doneDTO TaskDTO
	if err := json.Unmarshal(w.Body.Bytes(), &doneDTO); err != nil {
		t.Fatalf("decode done dto: %v", err)
	}
	if doneDTO.Status != "done" {
		t.Fatalf("status=%q, want done", doneDTO.Status)
	}
}
