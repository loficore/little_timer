// Package mcp 提供 little-timer 的 MCP server（Streamable HTTP 与任务工具）。
//
// 工具 handler 直接调用 use-case 层（internal/tasks 等），不内置 LLM；
// 错误统一映射为结构化 {"error":{"code","message"}} 并标记 tool error。
package mcp

import (
	"encoding/json"
	"errors"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	procapp "little-timer/internal/app"
	"little-timer/internal/domain"
	httpapp "little-timer/internal/http/app"
	"little-timer/internal/schedule"
	"little-timer/internal/tasks"
)

// noArgsIn 是无需入参的工具的空输入类型。
type noArgsIn struct{}

// NewServer 创建注册了全部工具的 MCP server。
func NewServer(a *httpapp.App) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{
		Name:    "little-timer",
		Version: procapp.Version,
	}, nil)
	registerTaskTools(s, a)
	registerProjectTools(s, a)
	registerTagTools(s, a)
	registerImportTool(s, a)
	registerScheduleTools(s, a)
	registerTimerTools(s, a)
	registerHabitTools(s, a)
	registerStatsTools(s, a)
	return s
}

// taskOps 返回任务用例层（与 HTTP handler 相同的时区接线）。
func taskOps(a *httpapp.App) *tasks.Operations {
	ops := tasks.New(a.SQLite.Tasks())
	if a.Settings != nil {
		offset := int(a.Settings.Config().Basic.Timezone)
		ops.SetLocation(time.FixedZone("", offset*3600))
	}
	return ops
}

// TaskDTO 是任务出参形状，与 HTTP handler 的 JSON 契约保持一致。
type TaskDTO struct {
	ID                 int64           `json:"id"`
	ParentID           *int64          `json:"parent_id,omitempty"`
	Title              string          `json:"title"`
	Notes              string          `json:"notes,omitempty"`
	Status             string          `json:"status"`
	DueDate            *string         `json:"due_date,omitempty"`
	ScheduledStart     *int64          `json:"scheduled_start,omitempty"`
	ScheduledEnd       *int64          `json:"scheduled_end,omitempty"`
	Pinned             bool            `json:"pinned"`
	EstimatedMinutes   int64           `json:"estimated_minutes"`
	OrderIndex         int64           `json:"order_index"`
	Source             string          `json:"source"`
	Version            int64           `json:"version"`
	PriorityScore      int             `json:"priority_score"`
	UrgencyScore       int             `json:"urgency_score"`
	EnergyRequired     int             `json:"energy_required"`
	ContextTag         string          `json:"context_tag"`
	BlockedBy          []int64         `json:"blocked_by,omitempty"`
	Subtasks           []SubtaskDTO    `json:"subtasks,omitempty"`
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

// TaskProjectDTO 是任务 DTO 内嵌的简化项目信息。
type TaskProjectDTO struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// TaskTagDTO 是任务 DTO 内嵌的简化标签信息。
type TaskTagDTO struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// SubtaskDTO 是子任务出参形状。
type SubtaskDTO struct {
	ID               int64  `json:"id"`
	TaskID           int64  `json:"task_id"`
	Title            string `json:"title"`
	Status           string `json:"status"`
	EstimatedMinutes int64  `json:"estimated_minutes"`
	OrderIndex       int64  `json:"order_index"`
	Version          int64  `json:"version"`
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

func toTaskDTO(item tasks.TaskWithSubtasks, nextTaskID *int64) TaskDTO {
	t := item.Task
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
	if item.Project != nil {
		dto.Project = &TaskProjectDTO{
			ID:    item.Project.ID,
			Name:  item.Project.Name,
			Color: item.Project.Color,
		}
	}
	dto.Tags = make([]TaskTagDTO, 0, len(item.Tags))
	for _, tg := range item.Tags {
		dto.Tags = append(dto.Tags, TaskTagDTO{ID: tg.ID, Name: tg.Name, Color: tg.Color})
	}
	for _, s := range item.Subtasks {
		dto.Subtasks = append(dto.Subtasks, toSubtaskDTO(s))
	}
	return dto
}

// toolErrorEnvelope 是工具错误的结构化返回形状。
type toolErrorEnvelope struct {
	Error toolErrorDetail `json:"error"`
}

type toolErrorDetail struct {
	Code      string  `json:"code"`
	Message   string  `json:"message"`
	BlockedBy []int64 `json:"blocked_by,omitempty"`
}

// toolErrorResult 把用例层错误映射为 MCP tool error（IsError=true），
// 内容块携带结构化 {"error":{"code","message"}}。
func toolErrorResult(err error, fallback string) *sdk.CallToolResult {
	detail := toolErrorDetail{Code: "internal_error", Message: fallback}
	var re *tasks.ScoreRangeError
	var tbe *tasks.TaskBlockedError
	var de *tasks.Error
	var se *schedule.Error
	switch {
	case errors.As(err, &re):
		detail = toolErrorDetail{Code: re.Code(), Message: re.Error()}
	case errors.As(err, &tbe):
		detail = toolErrorDetail{Code: tbe.Code(), Message: tbe.Error(), BlockedBy: tbe.BlockedBy}
	case errors.As(err, &de):
		detail = toolErrorDetail{Code: de.Code, Message: de.Message}
	case errors.As(err, &se):
		detail = toolErrorDetail{Code: se.Code, Message: se.Message}
	}
	env := toolErrorEnvelope{Error: detail}
	b, _ := json.Marshal(env)
	return &sdk.CallToolResult{
		Content:           []sdk.Content{&sdk.TextContent{Text: string(b)}},
		StructuredContent: env,
		IsError:           true,
	}
}

// textResult 返回带简短文本摘要的 tool result；结构化输出由 SDK 根据
// 返回的 Out 值自动填充。
func textResult(summary string) *sdk.CallToolResult {
	return &sdk.CallToolResult{
		Content: []sdk.Content{&sdk.TextContent{Text: summary}},
	}
}
