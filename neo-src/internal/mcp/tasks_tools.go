package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"little-timer/internal/domain"
	httpapp "little-timer/internal/http/app"
	"little-timer/internal/tasks"
)

// ---- 任务工具输入/输出 ----

type taskListIn struct {
	Status          string  `json:"status,omitempty" jsonschema:"task status filter (inbox|active|done|archived)"`
	ParentID        *int64  `json:"parent_id,omitempty" jsonschema:"filter by parent task id"`
	ProjectID       *int64  `json:"project_id,omitempty" jsonschema:"filter by project id"`
	Tag             string  `json:"tag,omitempty" jsonschema:"filter by tag name"`
	Q               string  `json:"q,omitempty" jsonschema:"keyword search in title and notes"`
	DueFrom         *string `json:"due_from,omitempty" jsonschema:"due date lower bound (YYYY-MM-DD)"`
	DueTo           *string `json:"due_to,omitempty" jsonschema:"due date upper bound (YYYY-MM-DD)"`
	ScheduledFrom   *int64  `json:"scheduled_from,omitempty" jsonschema:"scheduled start lower bound (unix seconds)"`
	ScheduledTo     *int64  `json:"scheduled_to,omitempty" jsonschema:"scheduled start upper bound (unix seconds)"`
	Blocked         *bool   `json:"blocked,omitempty" jsonschema:"only blocked tasks when true"`
	IncludeArchived *bool   `json:"include_archived,omitempty" jsonschema:"include archived tasks"`
	Limit           int     `json:"limit,omitempty" jsonschema:"page size (default 100, max 1000)"`
	Offset          int     `json:"offset,omitempty" jsonschema:"page offset"`
}

type taskListOut struct {
	Tasks []TaskDTO `json:"tasks"`
}

type taskGetIn struct {
	ID int64 `json:"id" jsonschema:"task id"`
}

type taskOut struct {
	Task TaskDTO `json:"task"`
}

type taskCreateIn struct {
	Title            string   `json:"title" jsonschema:"task title"`
	Notes            string   `json:"notes,omitempty" jsonschema:"task notes"`
	ProjectID        *int64   `json:"project_id,omitempty" jsonschema:"project id"`
	Tags             []string `json:"tags,omitempty" jsonschema:"tag names"`
	DueDate          *string  `json:"due_date,omitempty" jsonschema:"due date (YYYY-MM-DD)"`
	ScheduledStart   *int64   `json:"scheduled_start,omitempty" jsonschema:"scheduled start (unix seconds)"`
	ScheduledEnd     *int64   `json:"scheduled_end,omitempty" jsonschema:"scheduled end (unix seconds)"`
	EstimatedMinutes int64    `json:"estimated_minutes,omitempty" jsonschema:"estimated minutes"`
	PriorityScore    *int     `json:"priority_score,omitempty" jsonschema:"priority score (1-5)"`
	UrgencyScore     *int     `json:"urgency_score,omitempty" jsonschema:"urgency score (1-10)"`
	EnergyRequired   *int     `json:"energy_required,omitempty" jsonschema:"energy required (1-3)"`
	ContextTag       *string  `json:"context_tag,omitempty" jsonschema:"context tag"`
	BlockedBy        []int64  `json:"blocked_by,omitempty" jsonschema:"blocker task ids"`
	ParentID         *int64   `json:"parent_id,omitempty" jsonschema:"parent task id (creates a subtask)"`
	RecurrenceRule   string   `json:"recurrence_rule,omitempty" jsonschema:"recurrence rule (RRULE subset, e.g. FREQ=DAILY)"`
	RecurrenceCount  int      `json:"recurrence_count,omitempty" jsonschema:"recurrence occurrence count"`
	RecurrenceUntil  *string  `json:"recurrence_until,omitempty" jsonschema:"recurrence end date (YYYY-MM-DD)"`
	Version          *int64   `json:"version,omitempty" jsonschema:"optional optimistic-lock version (ignored on create)"`
}

type taskUpdateIn struct {
	ID               int64    `json:"id" jsonschema:"task id"`
	Version          int64    `json:"version" jsonschema:"optimistic-lock version of the task"`
	Title            *string  `json:"title,omitempty" jsonschema:"new title"`
	Notes            *string  `json:"notes,omitempty" jsonschema:"new notes"`
	DueDate          *string  `json:"due_date,omitempty" jsonschema:"due date (YYYY-MM-DD)"`
	Status           string   `json:"status,omitempty" jsonschema:"new status (inbox|active|done|archived)"`
	Force            *bool    `json:"force,omitempty" jsonschema:"skip blocker check when completing"`
	ParentID         *int64   `json:"parent_id,omitempty" jsonschema:"parent task id"`
	ScheduledStart   *int64   `json:"scheduled_start,omitempty" jsonschema:"scheduled start (unix seconds)"`
	ScheduledEnd     *int64   `json:"scheduled_end,omitempty" jsonschema:"scheduled end (unix seconds)"`
	Pinned           *bool    `json:"pinned,omitempty" jsonschema:"pinned flag"`
	OrderIndex       *int64   `json:"order_index,omitempty" jsonschema:"manual order index"`
	EstimatedMinutes *int64   `json:"estimated_minutes,omitempty" jsonschema:"estimated minutes"`
	PriorityScore    *int     `json:"priority_score,omitempty" jsonschema:"priority score (1-5)"`
	UrgencyScore     *int     `json:"urgency_score,omitempty" jsonschema:"urgency score (1-10)"`
	EnergyRequired   *int     `json:"energy_required,omitempty" jsonschema:"energy required (1-3)"`
	ContextTag       *string  `json:"context_tag,omitempty" jsonschema:"context tag"`
	ProjectID        *int64   `json:"project_id,omitempty" jsonschema:"project id"`
	Tags             []string `json:"tags,omitempty" jsonschema:"replace all tag names (empty array clears)"`
	BlockedBy        []int64  `json:"blocked_by,omitempty" jsonschema:"replace all blocker task ids (empty array clears)"`
	RecurrenceRule   *string  `json:"recurrence_rule,omitempty" jsonschema:"recurrence rule (empty string clears)"`
	RecurrenceCount  *int     `json:"recurrence_count,omitempty" jsonschema:"recurrence occurrence count"`
	RecurrenceUntil  *string  `json:"recurrence_until,omitempty" jsonschema:"recurrence end date (YYYY-MM-DD)"`

	// 以下字段记录 JSON 显式 null（清空语义），与"缺字段（不变）"区分。
	// 指针字段无法区分两者，故由 UnmarshalJSON 探测原始键填充。
	clearDueDate         bool
	clearParentID        bool
	clearScheduledStart  bool
	clearScheduledEnd    bool
	clearProjectID       bool
	clearRecurrenceUntil bool
}

// UnmarshalJSON 区分 "缺字段 / 显式 null / 有值" 三态，与 HTTP PATCH 语义一致。
// 字段类型保持 *T，使 go-sdk 推导出的 JSON schema 仍是可空的基础类型。
func (in *taskUpdateIn) UnmarshalJSON(data []byte) error {
	type alias taskUpdateIn
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*in = taskUpdateIn(a)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	isNull := func(key string) bool {
		v, ok := raw[key]
		return ok && bytes.Equal(bytes.TrimSpace(v), []byte("null"))
	}
	in.clearDueDate = isNull("due_date")
	in.clearParentID = isNull("parent_id")
	in.clearScheduledStart = isNull("scheduled_start")
	in.clearScheduledEnd = isNull("scheduled_end")
	in.clearProjectID = isNull("project_id")
	in.clearRecurrenceUntil = isNull("recurrence_until")
	return nil
}

type taskCompleteIn struct {
	ID      int64 `json:"id" jsonschema:"task id"`
	Version int64 `json:"version" jsonschema:"optimistic-lock version of the task"`
	Force   *bool `json:"force,omitempty" jsonschema:"skip blocker check when completing"`
}

type taskDeleteIn struct {
	ID      int64 `json:"id" jsonschema:"task id"`
	Version int64 `json:"version" jsonschema:"optimistic-lock version of the task"`
}

type taskDeleteOut struct {
	Deleted bool `json:"deleted"`
}

type taskExportIn struct {
	Format string `json:"format,omitempty" jsonschema:"export format: json (default) or markdown"`
}

type taskExportOut struct {
	Format string `json:"format"`
	// Payload 是 JSON 导出结构（tasks.ExportPayload）。字段用 any 是为了
	// 避开递归类型 ExportTask.Subtasks 导致的 schema 推断环。
	Payload  any    `json:"payload,omitempty"`
	Markdown string `json:"markdown,omitempty"`
}

type subtaskCreateIn struct {
	TaskID           int64   `json:"task_id" jsonschema:"parent task id"`
	Title            string  `json:"title" jsonschema:"subtask title"`
	EstimatedMinutes int     `json:"estimated_minutes,omitempty" jsonschema:"estimated minutes"`
	DueDate          *string `json:"due_date,omitempty" jsonschema:"due date (YYYY-MM-DD)"`
	OrderIndex       int     `json:"order_index,omitempty" jsonschema:"manual order index"`
}

type subtaskOut struct {
	Subtask SubtaskDTO `json:"subtask"`
}

type subtaskUpdateIn struct {
	ID               int64   `json:"id" jsonschema:"subtask id"`
	Version          int64   `json:"version" jsonschema:"optimistic-lock version of the subtask"`
	Title            *string `json:"title,omitempty" jsonschema:"new title"`
	Status           *string `json:"status,omitempty" jsonschema:"new status (active|done|archived)"`
	EstimatedMinutes *int64  `json:"estimated_minutes,omitempty" jsonschema:"estimated minutes"`
	OrderIndex       *int64  `json:"order_index,omitempty" jsonschema:"manual order index"`
}

type subtaskUpdateOut struct {
	Updated bool `json:"updated"`
}

type subtaskDeleteIn struct {
	ID      int64  `json:"id" jsonschema:"subtask id"`
	Version *int64 `json:"version,omitempty" jsonschema:"optional optimistic-lock version (ignored by delete)"`
}

type subtaskDeleteOut struct {
	Deleted bool `json:"deleted"`
}

// registerTaskTools 注册首批任务与子任务工具。
func registerTaskTools(s *sdk.Server, a *httpapp.App) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_list",
		Description: "List tasks with optional filters; returns {tasks: [...]} including subtasks, project and tags.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in taskListIn) (*sdk.CallToolResult, taskListOut, error) {
		if in.Limit < 0 || in.Offset < 0 {
			return toolErrorResult(&tasks.Error{Code: "invalid_pagination", Message: "invalid pagination"}, ""), taskListOut{}, nil
		}
		limit := in.Limit
		if limit == 0 {
			limit = 100
		}
		if limit > 1000 {
			limit = 1000
		}
		blockedOnly := in.Blocked != nil && *in.Blocked
		includeArchived := in.IncludeArchived != nil && *in.IncludeArchived
		rows, err := taskOps(a).ListFiltered(tasks.ListFilter{
			Status:          in.Status,
			ParentID:        in.ParentID,
			ProjectID:       in.ProjectID,
			Tag:             in.Tag,
			Query:           in.Q,
			DueFrom:         in.DueFrom,
			DueTo:           in.DueTo,
			ScheduledFrom:   in.ScheduledFrom,
			ScheduledTo:     in.ScheduledTo,
			BlockedOnly:     blockedOnly,
			IncludeArchived: includeArchived,
			Limit:           limit,
			Offset:          in.Offset,
		})
		if err != nil {
			return toolErrorResult(err, "list failed"), taskListOut{}, nil
		}
		out := taskListOut{Tasks: make([]TaskDTO, 0, len(rows))}
		for i := range rows {
			out.Tasks = append(out.Tasks, toTaskDTO(rows[i], nil))
		}
		return textResult(fmt.Sprintf("found %d task(s)", len(out.Tasks))), out, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_get",
		Description: "Get one task by id, including subtasks, project and tags.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in taskGetIn) (*sdk.CallToolResult, taskOut, error) {
		item, err := taskOps(a).GetDetail(in.ID)
		if err != nil {
			return toolErrorResult(err, "get failed"), taskOut{}, nil
		}
		dto := toTaskDTO(item, nil)
		return textResult(fmt.Sprintf("task #%d: %s", dto.ID, dto.Title)), taskOut{Task: dto}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_create",
		Description: "Create a task (optionally with project, tags, schedule, scores, blockers, recurrence).",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in taskCreateIn) (*sdk.CallToolResult, taskOut, error) {
		ops := taskOps(a)
		id, err := ops.Create(tasks.CreateInput{
			Title:            in.Title,
			Notes:            in.Notes,
			Source:           "mcp",
			ProjectID:        in.ProjectID,
			Tags:             in.Tags,
			DueDate:          in.DueDate,
			ScheduledStart:   in.ScheduledStart,
			ScheduledEnd:     in.ScheduledEnd,
			EstimatedMinutes: in.EstimatedMinutes,
			PriorityScore:    in.PriorityScore,
			UrgencyScore:     in.UrgencyScore,
			EnergyRequired:   in.EnergyRequired,
			ContextTag:       in.ContextTag,
			BlockedBy:        in.BlockedBy,
			ParentID:         in.ParentID,
			RecurrenceRule:   in.RecurrenceRule,
			RecurrenceCount:  in.RecurrenceCount,
			RecurrenceUntil:  in.RecurrenceUntil,
		})
		if err != nil {
			return toolErrorResult(err, "create failed"), taskOut{}, nil
		}
		item, err := ops.GetDetail(id)
		if err != nil {
			return toolErrorResult(err, "create failed"), taskOut{}, nil
		}
		dto := toTaskDTO(item, nil)
		return textResult(fmt.Sprintf("created task #%d: %s", dto.ID, dto.Title)), taskOut{Task: dto}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_update",
		Description: "Update a task with optimistic locking (version required). Supports status, fields, tags, blockers and recurrence.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in taskUpdateIn) (*sdk.CallToolResult, taskOut, error) {
		patch := tasks.UpdatePatch{
			Title:                in.Title,
			Notes:                in.Notes,
			DueDate:              in.DueDate,
			ClearDueDate:         in.clearDueDate,
			Force:                in.Force,
			ParentID:             in.ParentID,
			ClearParentID:        in.clearParentID,
			ScheduledStart:       in.ScheduledStart,
			ClearScheduledStart:  in.clearScheduledStart,
			ScheduledEnd:         in.ScheduledEnd,
			ClearScheduledEnd:    in.clearScheduledEnd,
			Pinned:               in.Pinned,
			OrderIndex:           in.OrderIndex,
			EstimatedMinutes:     in.EstimatedMinutes,
			PriorityScore:        in.PriorityScore,
			UrgencyScore:         in.UrgencyScore,
			EnergyRequired:       in.EnergyRequired,
			ContextTag:           in.ContextTag,
			ProjectID:            in.ProjectID,
			ClearProjectID:       in.clearProjectID,
			RecurrenceRule:       in.RecurrenceRule,
			RecurrenceCount:      in.RecurrenceCount,
			RecurrenceUntil:      in.RecurrenceUntil,
			ClearRecurrenceUntil: in.clearRecurrenceUntil,
		}
		if in.Status != "" && domain.IsValidTaskStatus(in.Status) {
			st := domain.TaskStatus(in.Status)
			patch.Status = &st
		}
		if in.Tags != nil {
			names := in.Tags
			patch.Tags = &names
		}
		if in.BlockedBy != nil {
			ids := in.BlockedBy
			patch.BlockedBy = &ids
		}
		return updateAndRead(a, in.ID, in.Version, patch, "update failed")
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_complete",
		Description: "Mark a task done with optimistic locking; recurring tasks spawn the next instance (returned as next_task_id).",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in taskCompleteIn) (*sdk.CallToolResult, taskOut, error) {
		done := domain.TaskStatusDone
		patch := tasks.UpdatePatch{Status: &done, Force: in.Force}
		return updateAndRead(a, in.ID, in.Version, patch, "complete failed")
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_delete",
		Description: "Delete a task (and its subtasks) with optimistic locking; version is required.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in taskDeleteIn) (*sdk.CallToolResult, taskDeleteOut, error) {
		if err := taskOps(a).Delete(in.ID, in.Version); err != nil {
			return toolErrorResult(err, "delete failed"), taskDeleteOut{}, nil
		}
		return textResult(fmt.Sprintf("deleted task #%d", in.ID)), taskDeleteOut{Deleted: true}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_export",
		Description: "Export all projects, tags and task trees as JSON (default) or Markdown.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in taskExportIn) (*sdk.CallToolResult, taskExportOut, error) {
		format := strings.ToLower(strings.TrimSpace(in.Format))
		if format == "" {
			format = "json"
		}
		ops := taskOps(a)
		switch format {
		case "json":
			payload, err := ops.ExportJSON()
			if err != nil {
				return toolErrorResult(err, "export failed"), taskExportOut{}, nil
			}
			return textResult(fmt.Sprintf("exported %d task(s) as json", len(payload.Tasks))), taskExportOut{
				Format:  "json",
				Payload: &payload,
			}, nil
		case "markdown", "md":
			md, err := ops.ExportMarkdown()
			if err != nil {
				return toolErrorResult(err, "export failed"), taskExportOut{}, nil
			}
			return textResult(fmt.Sprintf("exported markdown (%d bytes)", len(md))), taskExportOut{
				Format:   "markdown",
				Markdown: md,
			}, nil
		default:
			return toolErrorResult(&tasks.Error{
				Code:    "invalid_format",
				Message: "unsupported format (allowed: json|markdown)",
			}, ""), taskExportOut{}, nil
		}
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "subtask_create",
		Description: "Create a subtask under a task.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in subtaskCreateIn) (*sdk.CallToolResult, subtaskOut, error) {
		sub, err := taskOps(a).CreateSubtask(in.TaskID, tasks.SubtaskInput{
			Title:            in.Title,
			EstimatedMinutes: in.EstimatedMinutes,
			DueDate:          in.DueDate,
			OrderIndex:       in.OrderIndex,
		})
		if err != nil {
			return toolErrorResult(err, "create failed"), subtaskOut{}, nil
		}
		dto := toSubtaskDTO(sub)
		return textResult(fmt.Sprintf("created subtask #%d under task #%d", dto.ID, in.TaskID)), subtaskOut{Subtask: dto}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "subtask_update",
		Description: "Update a subtask with optimistic locking (version required).",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in subtaskUpdateIn) (*sdk.CallToolResult, subtaskUpdateOut, error) {
		patch := tasks.SubtaskPatch{
			Title:            in.Title,
			EstimatedMinutes: in.EstimatedMinutes,
			OrderIndex:       in.OrderIndex,
		}
		if in.Status != nil {
			st := domain.SubtaskStatus(*in.Status)
			patch.Status = &st
		}
		if err := taskOps(a).UpdateSubtask(in.ID, patch, in.Version); err != nil {
			return toolErrorResult(err, "update failed"), subtaskUpdateOut{}, nil
		}
		return textResult(fmt.Sprintf("updated subtask #%d", in.ID)), subtaskUpdateOut{Updated: true}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "subtask_delete",
		Description: "Delete a subtask.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in subtaskDeleteIn) (*sdk.CallToolResult, subtaskDeleteOut, error) {
		if err := taskOps(a).DeleteSubtask(in.ID); err != nil {
			return toolErrorResult(err, "delete failed"), subtaskDeleteOut{}, nil
		}
		return textResult(fmt.Sprintf("deleted subtask #%d", in.ID)), subtaskDeleteOut{Deleted: true}, nil
	})
}

// updateAndRead 是 task_update / task_complete 共用的乐观锁更新 + 回读流程。
func updateAndRead(a *httpapp.App, id, version int64, patch tasks.UpdatePatch, fallback string) (*sdk.CallToolResult, taskOut, error) {
	ops := taskOps(a)
	res, err := ops.Update(id, patch, version)
	if err != nil {
		return toolErrorResult(err, fallback), taskOut{}, nil
	}
	item, err := ops.GetDetail(id)
	if err != nil {
		return toolErrorResult(err, fallback), taskOut{}, nil
	}
	dto := toTaskDTO(item, res.NextTaskID)
	summary := fmt.Sprintf("updated task #%d: %s", dto.ID, dto.Title)
	if res.NextTaskID != nil {
		summary += fmt.Sprintf(" (next task #%d)", *res.NextTaskID)
	}
	return textResult(summary), taskOut{Task: dto}, nil
}
