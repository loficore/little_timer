// Package handlers —— /api/tasks/* 与 /api/tasks/:id/subtasks/* 端点。
//
// 本文件只做 transport 绑定:JSON 三态探测、URL 参数解析、tasks.Error →
// HTTP 状态码映射。乐观锁、字段语义全在 internal/tasks(issue #66)。
package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"little-timer/internal/domain"
	"little-timer/internal/http/app"
	"little-timer/internal/http/middleware"
	"little-timer/internal/tasks"
)

// TaskDTO 是出参形状,与前端 bindings 对齐。
type TaskDTO struct {
	ID               int64   `json:"id"`
	ParentID         *int64  `json:"parent_id,omitempty"`
	Title            string  `json:"title"`
	Notes            string  `json:"notes,omitempty"`
	Status           string  `json:"status"`
	DueDate          *string `json:"due_date,omitempty"`
	ScheduledStart   *int64  `json:"scheduled_start,omitempty"`
	ScheduledEnd     *int64  `json:"scheduled_end,omitempty"`
	Pinned           bool    `json:"pinned"`
	EstimatedMinutes int64   `json:"estimated_minutes"`
	OrderIndex       int64   `json:"order_index"`
	Source           string  `json:"source"`
	// v11:5 维调度评分 + 乐观锁版本号(见 scheduler 设计 §3.1)。BlockedBy
	// 为空切片时 omitempty 不出现在 JSON 里,与 domain.TaskRow 对齐。
	Version        int64        `json:"version"`
	PriorityScore  int          `json:"priority_score"`
	UrgencyScore   int          `json:"urgency_score"`
	EnergyRequired int          `json:"energy_required"`
	ContextTag     string       `json:"context_tag"`
	BlockedBy      []int64      `json:"blocked_by,omitempty"`
	Subtasks       []SubtaskDTO `json:"subtasks,omitempty"`
	// v13：项目/标签/完成时间/重复/重复生成结果
	ProjectID          *int64          `json:"project_id,omitempty"`
	Project            *TaskProjectDTO `json:"project"`
	Tags               []TaskTagDTO    `json:"tags"`
	CompletedAt        *string         `json:"completed_at,omitempty"`
	RecurrenceRule     string          `json:"recurrence_rule"`
	RecurrenceCount    int             `json:"recurrence_count"`
	RecurrenceUntil    *string         `json:"recurrence_until,omitempty"`
	RecurrenceSeriesID *int64          `json:"recurrence_series_id,omitempty"`
	NextTaskID         *int64          `json:"next_task_id,omitempty"`
	CreatedAt          string          `json:"created_at"`
	UpdatedAt          string          `json:"updated_at"`
}

// TaskProjectDTO 是任务 DTO 内嵌的简化项目信息 {id,name,color}。
type TaskProjectDTO struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// TaskTagDTO 是任务 DTO 内嵌的简化标签信息 {id,name,color}。
type TaskTagDTO struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// SubtaskDTO 是子任务的出参形状。
type SubtaskDTO struct {
	ID               int64  `json:"id"`
	TaskID           int64  `json:"task_id"`
	Title            string `json:"title"`
	Status           string `json:"status"`
	EstimatedMinutes int64  `json:"estimated_minutes"`
	OrderIndex       int64  `json:"order_index"`
	// Version 是子任务自己的乐观锁版本（不是父任务的）。
	Version int64 `json:"version"`
}

func toTaskDTO(t *domain.TaskRow, subs []domain.SubtaskRow) TaskDTO {
	return toTaskDTOWithMeta(t, subs, nil, nil, nil)
}

// toTaskDTOWithMeta 是 TaskDTO 的唯一转换点：补齐 project/tags/重复/完成时间。
func toTaskDTOWithMeta(t *domain.TaskRow, subs []domain.SubtaskRow,
	project *domain.Project, tags []domain.Tag, nextTaskID *int64) TaskDTO {
	dto := TaskDTO{
		ID:                 t.ID,
		ParentID:           t.ParentID,
		Title:              t.Title,
		Notes:              t.Notes,
		Status:             string(t.Status),
		DueDate:            t.DueDate,
		ScheduledStart:     t.ScheduledStart,
		ScheduledEnd:       t.ScheduledEnd,
		Pinned:             t.Pinned,
		EstimatedMinutes:   t.EstimatedMinutes,
		OrderIndex:         t.OrderIndex,
		Source:             t.Source,
		Version:            t.Version,
		PriorityScore:      t.PriorityScore,
		UrgencyScore:       t.UrgencyScore,
		EnergyRequired:     t.EnergyRequired,
		ContextTag:         t.ContextTag,
		BlockedBy:          t.BlockedBy,
		ProjectID:          t.ProjectID,
		RecurrenceRule:     t.RecurrenceRule,
		RecurrenceCount:    t.RecurrenceCount,
		RecurrenceUntil:    t.RecurrenceUntil,
		RecurrenceSeriesID: t.RecurrenceSeriesID,
		NextTaskID:         nextTaskID,
		CreatedAt:          t.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt:          t.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if t.CompletedAt != nil {
		s := t.CompletedAt.Format("2006-01-02T15:04:05Z07:00")
		dto.CompletedAt = &s
	}
	if project != nil {
		dto.Project = &TaskProjectDTO{ID: project.ID, Name: project.Name, Color: project.Color}
	}
	dto.Tags = make([]TaskTagDTO, 0, len(tags))
	for _, tg := range tags {
		dto.Tags = append(dto.Tags, TaskTagDTO{ID: tg.ID, Name: tg.Name, Color: tg.Color})
	}
	for _, s := range subs {
		// 复用唯一转换函数，避免这里漏字段（曾经漏了 version，导致前端拿到 0
		// 去 PATCH 子任务必然 409）。
		dto.Subtasks = append(dto.Subtasks, toSubtaskDTO(s))
	}
	return dto
}

// taskWithSubtasksToDTO 把用例层的聚合结果转为 DTO。
func taskWithSubtasksToDTO(item tasks.TaskWithSubtasks) TaskDTO {
	return toTaskDTOWithMeta(&item.Task, item.Subtasks, item.Project, item.Tags, nil)
}

// taskDTOFromRow 把单行 task 转成 DTO(不带子任务)。供 /scores 等只需要
// task 本身的分支复用,避免每次都拉取子任务。
func taskDTOFromRow(t *domain.TaskRow) TaskDTO {
	return toTaskDTO(t, nil)
}

// taskOps 返回任务用例层。Store 由 storage.TaskStore 直接满足,构造
// 成本只有一个 struct,无需在 App 上缓存(也不让 handler import storage)。
func taskOps(a *app.App) *tasks.Operations {
	ops := tasks.New(a.SQLite.Tasks())
	if a.Settings != nil {
		offset := int(a.Settings.Config().Basic.Timezone)
		ops.SetLocation(time.FixedZone("", offset*3600))
	}
	return ops
}

// respondTaskError 是 tasks.Error → HTTP 状态码的唯一映射点
// (issue #66:「409 只在一处映射」)。fallback 用于非类型化错误(500)的
// 文案,保持各端点的既有措辞。
func respondTaskError(c *gin.Context, err error, fallback string) {
	var re *tasks.ScoreRangeError
	if errors.As(err, &re) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": re.Error(),
			"code":  re.Code(),
			"field": re.Field,
			"value": re.Value,
			"range": [2]int{re.Min, re.Max},
		})
		return
	}
	var tbe *tasks.TaskBlockedError
	if errors.As(err, &tbe) {
		blocked := tbe.BlockedBy
		if blocked == nil {
			blocked = []int64{}
		}
		c.JSON(http.StatusConflict, gin.H{
			"code":       "task_blocked",
			"error":      "task blocked",
			"blocked_by": blocked,
		})
		return
	}
	var de *tasks.Error
	if errors.As(err, &de) {
		switch de.Code {
		case tasks.ErrVersionConflict.Code:
			respondVersionConflict(c, "", true, nil)
			return
		case tasks.ErrNotFound.Code:
			c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "task not found"})
			return
		case tasks.ErrInvalidSubtaskStatus.Code:
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": de.Message})
			return
		case tasks.ErrTitleRequired.Code:
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": de.Message})
			return
		case tasks.ErrBlockedByCycle.Code:
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": de.Message, "code": de.Code})
			return
		case tasks.ErrRecurrenceOnSubtask.Code:
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": de.Message, "code": de.Code})
			return
		case tasks.ErrInvalidRecurrence.Code:
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": de.Message, "code": de.Code})
			return
		case tasks.ErrTagNameRequired.Code:
			// 也覆盖 Create/Update 的 invalid_tag（超长标签名）。
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": de.Message, "code": de.Code})
			return
		}
	}
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": fallback})
}

// queryInt64Ptr 解析可选的 int64 query 参数。
func queryInt64Ptr(c *gin.Context, name string) (*int64, error) {
	raw := c.Query(name)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, &handlerError{message: "invalid " + name}
	}
	return &v, nil
}

// queryStringPtr 解析可选的 string query 参数（缺失为空）。
func queryStringPtr(c *gin.Context, name string) *string {
	raw := c.Query(name)
	if raw == "" {
		return nil
	}
	return &raw
}

// TaskList GET /api/tasks?status=&parent_id=&project_id=&tag=&q=&due_from=
//
//	&due_to=&scheduled_from=&scheduled_to=&blocked=&include_archived=&limit=&offset=
func TaskList(c *gin.Context) {
	a := appFromCtx(c)
	limit, offset, valid := parsePagination(c)
	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid pagination"})
		return
	}
	f := tasks.ListFilter{
		Status:  c.Query("status"),
		Tag:     c.Query("tag"),
		Query:   c.Query("q"),
		DueFrom: queryStringPtr(c, "due_from"),
		DueTo:   queryStringPtr(c, "due_to"),
		Limit:   limit,
		Offset:  offset,
	}
	var err error
	if f.ParentID, err = queryInt64Ptr(c, "parent_id"); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid parent_id"})
		return
	}
	if f.ProjectID, err = queryInt64Ptr(c, "project_id"); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid project_id"})
		return
	}
	if f.ScheduledFrom, err = queryInt64Ptr(c, "scheduled_from"); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid scheduled_from"})
		return
	}
	if f.ScheduledTo, err = queryInt64Ptr(c, "scheduled_to"); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid scheduled_to"})
		return
	}
	if raw := c.Query("blocked"); raw != "" {
		v, perr := strconv.ParseBool(raw)
		if perr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid blocked"})
			return
		}
		f.BlockedOnly = v
	}
	if raw := c.Query("include_archived"); raw != "" {
		v, perr := strconv.ParseBool(raw)
		if perr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid include_archived"})
			return
		}
		f.IncludeArchived = v
	}
	rows, err := taskOps(a).ListFiltered(f)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "list failed"})
		return
	}
	out := make([]TaskDTO, 0, len(rows))
	for i := range rows {
		out = append(out, taskWithSubtasksToDTO(rows[i]))
	}
	c.JSON(http.StatusOK, out)
}

// TaskGet GET /api/tasks/:id
func TaskGet(c *gin.Context) {
	a := appFromCtx(c)
	id, err := parseInt64Param(c, "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid id"})
		return
	}
	item, err := taskOps(a).GetDetail(id)
	if err != nil {
		respondTaskError(c, err, "get failed")
		return
	}
	c.JSON(http.StatusOK, taskWithSubtasksToDTO(item))
}

// TaskCreate POST /api/tasks —— 直接建一条任务（支持扩展字段）
func TaskCreate(c *gin.Context) {
	a := appFromCtx(c)
	var req struct {
		Title            string   `json:"title"`
		Notes            string   `json:"notes"`
		ProjectID        *int64   `json:"project_id"`
		Tags             []string `json:"tags"`
		DueDate          *string  `json:"due_date"`
		ScheduledStart   *int64   `json:"scheduled_start"`
		ScheduledEnd     *int64   `json:"scheduled_end"`
		EstimatedMinutes int64    `json:"estimated_minutes"`
		PriorityScore    *int     `json:"priority_score"`
		UrgencyScore     *int     `json:"urgency_score"`
		EnergyRequired   *int     `json:"energy_required"`
		ContextTag       *string  `json:"context_tag"`
		BlockedBy        []int64  `json:"blocked_by"`
		ParentID         *int64   `json:"parent_id"`
		RecurrenceRule   string   `json:"recurrence_rule"`
		RecurrenceCount  int      `json:"recurrence_count"`
		RecurrenceUntil  *string  `json:"recurrence_until"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid json"})
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "title required"})
		return
	}
	taskID, err := taskOps(a).Create(tasks.CreateInput{
		Title:            req.Title,
		Notes:            req.Notes,
		Source:           "manual",
		ProjectID:        req.ProjectID,
		Tags:             req.Tags,
		DueDate:          req.DueDate,
		ScheduledStart:   req.ScheduledStart,
		ScheduledEnd:     req.ScheduledEnd,
		EstimatedMinutes: req.EstimatedMinutes,
		PriorityScore:    req.PriorityScore,
		UrgencyScore:     req.UrgencyScore,
		EnergyRequired:   req.EnergyRequired,
		ContextTag:       req.ContextTag,
		BlockedBy:        req.BlockedBy,
		ParentID:         req.ParentID,
		RecurrenceRule:   req.RecurrenceRule,
		RecurrenceCount:  req.RecurrenceCount,
		RecurrenceUntil:  req.RecurrenceUntil,
	})
	if err != nil {
		respondTaskError(c, err, "create failed")
		return
	}
	item, err := taskOps(a).GetDetail(taskID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "create failed"})
		return
	}
	c.JSON(http.StatusOK, taskWithSubtasksToDTO(item))
}

// TaskUpdate PATCH /api/tasks/:id —— 指针语义更新
//
// 用 json.RawMessage 探测键是否存在以及值是否为 JSON null,以明确区分
// "缺字段(不动) / 显式 null(置 NULL) / 有值(更新)" 三种语义。
func TaskUpdate(c *gin.Context) {
	a := appFromCtx(c)
	id, err := parseInt64Param(c, "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid id"})
		return
	}
	rawBody, err := c.GetRawData()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "read body"})
		return
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &probe); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid json"})
		return
	}
	var body map[string]any
	_ = json.Unmarshal(rawBody, &body)

	var patch tasks.UpdatePatch
	if v, ok := body["title"].(string); ok {
		patch.Title = &v
	}
	if v, ok := body["notes"].(string); ok {
		patch.Notes = &v
	}
	// due_date: 三态(缺/显式 null/值)
	if rm, ok := probe["due_date"]; ok {
		if isJSONNull(rm) {
			patch.ClearDueDate = true
		} else if v, ok := body["due_date"].(string); ok {
			patch.DueDate = &v
		}
	}
	if v, ok := body["status"].(string); ok && domain.IsValidTaskStatus(v) {
		s := domain.TaskStatus(v)
		patch.Status = &s
	}
	if v, ok := body["force"].(bool); ok {
		patch.Force = &v
	}
	if rm, ok := probe["parent_id"]; ok {
		if isJSONNull(rm) {
			patch.ClearParentID = true
		} else if v, ok := body["parent_id"].(float64); ok {
			pid := int64(v)
			patch.ParentID = &pid
		}
	}
	if rm, ok := probe["scheduled_start"]; ok {
		if isJSONNull(rm) {
			patch.ClearScheduledStart = true
		} else if v, ok := body["scheduled_start"].(float64); ok {
			s := int64(v)
			patch.ScheduledStart = &s
		}
	}
	if rm, ok := probe["scheduled_end"]; ok {
		if isJSONNull(rm) {
			patch.ClearScheduledEnd = true
		} else if v, ok := body["scheduled_end"].(float64); ok {
			s := int64(v)
			patch.ScheduledEnd = &s
		}
	}
	if v, ok := body["pinned"].(bool); ok {
		patch.Pinned = &v
	}
	if v, ok := body["order_index"].(float64); ok {
		o := int64(v)
		patch.OrderIndex = &o
	}
	if v, ok := body["estimated_minutes"].(float64); ok {
		e := int64(v)
		patch.EstimatedMinutes = &e
	}
	if v, ok := body["priority_score"].(float64); ok {
		s := int(v)
		patch.PriorityScore = &s
	}
	if v, ok := body["urgency_score"].(float64); ok {
		s := int(v)
		patch.UrgencyScore = &s
	}
	if v, ok := body["energy_required"].(float64); ok {
		s := int(v)
		patch.EnergyRequired = &s
	}
	if v, ok := body["context_tag"].(string); ok {
		patch.ContextTag = &v
	}
	// project_id: 三态(缺/显式 null/值)
	if rm, ok := probe["project_id"]; ok {
		if isJSONNull(rm) {
			patch.ClearProjectID = true
		} else if v, ok := body["project_id"].(float64); ok {
			pid := int64(v)
			patch.ProjectID = &pid
		}
	}
	// tags: 显式 null 清空；数组全量替换
	if rm, ok := probe["tags"]; ok {
		if isJSONNull(rm) {
			patch.ClearTags = true
		} else if arr, ok := body["tags"].([]any); ok {
			names := make([]string, 0, len(arr))
			for _, e := range arr {
				if s, ok := e.(string); ok {
					names = append(names, s)
				}
			}
			patch.Tags = &names
		}
	}
	// blocked_by: 显式 null 清空；数组全量替换
	if rm, ok := probe["blocked_by"]; ok {
		if isJSONNull(rm) {
			patch.ClearBlockedBy = true
		} else if arr, ok := body["blocked_by"].([]any); ok {
			ids := make([]int64, 0, len(arr))
			for _, e := range arr {
				if f, ok := e.(float64); ok {
					ids = append(ids, int64(f))
				}
			}
			patch.BlockedBy = &ids
		}
	}
	// recurrence_rule: null 或空串 → 清空规则（同时清 count/until）
	if rm, ok := probe["recurrence_rule"]; ok {
		if isJSONNull(rm) {
			patch.ClearRecurrenceRule = true
		} else if v, ok := body["recurrence_rule"].(string); ok {
			if strings.TrimSpace(v) == "" {
				patch.ClearRecurrenceRule = true
			} else {
				patch.RecurrenceRule = &v
			}
		}
	}
	if v, ok := body["recurrence_count"].(float64); ok {
		cnt := int(v)
		patch.RecurrenceCount = &cnt
	}
	if rm, ok := probe["recurrence_until"]; ok {
		if isJSONNull(rm) {
			patch.ClearRecurrenceUntil = true
		} else if v, ok := body["recurrence_until"].(string); ok {
			patch.RecurrenceUntil = &v
		}
	}

	res, err := taskOps(a).Update(id, patch, middleware.GetVersion(c))
	if err != nil {
		respondTaskError(c, err, "update failed")
		return
	}
	item, err := taskOps(a).GetDetail(id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "update failed"})
		return
	}
	dto := taskWithSubtasksToDTO(item)
	dto.NextTaskID = res.NextTaskID
	c.JSON(http.StatusOK, dto)
}

// TaskDelete DELETE /api/tasks/:id
func TaskDelete(c *gin.Context) {
	a := appFromCtx(c)
	id, err := parseInt64Param(c, "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid id"})
		return
	}
	// C1 fix:删除也走乐观锁 —— 用 ConflictGuard 解析出的期望版本,
	// 0 行受影响(版本不符/task 不存在)→ 409。
	if err := taskOps(a).Delete(id, middleware.GetVersion(c)); err != nil {
		respondTaskError(c, err, "delete failed")
		return
	}
	c.Status(http.StatusNoContent)
}

// SubtaskCreate POST /api/tasks/:id/subtasks
func SubtaskCreate(c *gin.Context) {
	a := appFromCtx(c)
	id, err := parseInt64Param(c, "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid task id"})
		return
	}
	var body struct {
		Title            string  `json:"title"`
		EstimatedMinutes int     `json:"estimated_minutes"`
		DueDate          *string `json:"due_date"`
		OrderIndex       int     `json:"order_index"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid json"})
		return
	}
	if body.Title == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "title required"})
		return
	}
	sub, err := taskOps(a).CreateSubtask(id, tasks.SubtaskInput{
		Title:            body.Title,
		EstimatedMinutes: body.EstimatedMinutes,
		DueDate:          body.DueDate,
		OrderIndex:       body.OrderIndex,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "create failed"})
		return
	}
	c.JSON(http.StatusOK, toSubtaskDTO(sub))
}

// SubtaskUpdate PATCH /api/tasks/:id/subtasks/:sub_id
func SubtaskUpdate(c *gin.Context) {
	a := appFromCtx(c)
	subID, err := parseInt64Param(c, "sub_id")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid sub_id"})
		return
	}
	var body map[string]any
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid json"})
		return
	}
	var patch tasks.SubtaskPatch
	if v, ok := body["title"].(string); ok {
		patch.Title = &v
	}
	if v, ok := body["status"].(string); ok {
		s := domain.SubtaskStatus(v)
		patch.Status = &s
	}
	if v, ok := body["estimated_minutes"].(float64); ok {
		e := int64(v)
		patch.EstimatedMinutes = &e
	}
	if v, ok := body["order_index"].(float64); ok {
		o := int64(v)
		patch.OrderIndex = &o
	}
	// C2 fix:子任务也走乐观锁。子任务本身是 tasks 行(带 parent_id 与
	// version),与 UpdateTask 同源同语义。
	if err := taskOps(a).UpdateSubtask(subID, patch, middleware.GetVersion(c)); err != nil {
		respondTaskError(c, err, "update failed")
		return
	}
	c.Status(http.StatusNoContent)
}

// SubtaskDelete DELETE /api/tasks/:id/subtasks/:sub_id
func SubtaskDelete(c *gin.Context) {
	a := appFromCtx(c)
	subID, err := parseInt64Param(c, "sub_id")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid sub_id"})
		return
	}
	if err := taskOps(a).DeleteSubtask(subID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "delete failed"})
		return
	}
	c.Status(http.StatusNoContent)
}

func toSubtaskDTO(s domain.SubtaskRow) SubtaskDTO {
	return SubtaskDTO{
		ID:               s.ID,
		TaskID:           s.TaskID,
		Title:            s.Title,
		Status:           string(s.Status),
		EstimatedMinutes: s.EstimatedMinutes,
		OrderIndex:       s.OrderIndex,
		Version:          s.Version,
	}
}

// isJSONNull 判断 RawMessage 是否就是 JSON 字面量 null。
func isJSONNull(rm json.RawMessage) bool {
	return strings.TrimSpace(string(rm)) == "null"
}

// parseInt64Param 把 URL 路径参数解析为 int64。
func parseInt64Param(c *gin.Context, name string) (int64, error) {
	return strconv.ParseInt(c.Param(name), 10, 64)
}
