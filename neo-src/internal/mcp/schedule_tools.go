package mcp

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	httpapp "little-timer/internal/http/app"
	"little-timer/internal/schedule"
	"little-timer/internal/scheduler"
	"little-timer/internal/tasks"
)

// ---- 排期工具输入输出 ----

type schedulePreviewIn struct {
	Date string `json:"date" jsonschema:"date to preview scheduling for (YYYY-MM-DD)"`
}

// schedulePlacementIn 是 schedule_apply 的单条入参（snake_case JSON 契约，
// 与前端 ScheduleApplyPlacement 一致）。
type schedulePlacementIn struct {
	TaskID         int64 `json:"task_id" jsonschema:"task id"`
	ScheduledStart int64 `json:"scheduled_start" jsonschema:"scheduled start (unix seconds)"`
	ScheduledEnd   int64 `json:"scheduled_end" jsonschema:"scheduled end (unix seconds)"`
	Version        int64 `json:"version" jsonschema:"optimistic-lock version of the task"`
}

type scheduleApplyIn struct {
	Placements []schedulePlacementIn `json:"placements" jsonschema:"placements to persist"`
}

type scheduleApplyOut struct {
	Applied int `json:"applied"`
}

// scheduleOpsFor 构造调度用例层（习惯时段当前为空实现）。
func scheduleOpsFor(a *httpapp.App) *schedule.Operations {
	return schedule.NewForSqlite(a.SQLite, schedule.EmptyHabitSlotSource{})
}

// registerScheduleTools 注册排期预览与落库工具。
func registerScheduleTools(s *sdk.Server, a *httpapp.App) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "schedule_preview",
		Description: "Preview the scheduling plan for a date without writing anything to the database.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in schedulePreviewIn) (*sdk.CallToolResult, scheduler.Plan, error) {
		date := strings.TrimSpace(in.Date)
		if date == "" {
			return toolErrorResult(&tasks.Error{Code: "invalid_date", Message: "date required"}, ""), scheduler.Plan{}, nil
		}
		plan, err := scheduleOpsFor(a).Preview(date)
		if err != nil {
			return toolErrorResult(err, "preview failed"), scheduler.Plan{}, nil
		}
		summary := fmt.Sprintf("preview %s: %d placement(s), %d unscheduled",
			plan.Date, len(plan.Placements), len(plan.Unscheduled))
		return textResult(summary), plan, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "schedule_apply",
		Description: "Persist scheduled_start/scheduled_end for placements in one transaction with optimistic locking (version required per placement).",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in scheduleApplyIn) (*sdk.CallToolResult, scheduleApplyOut, error) {
		if len(in.Placements) == 0 {
			return toolErrorResult(&tasks.Error{Code: "invalid_placements", Message: "placements required"}, ""), scheduleApplyOut{}, nil
		}
		placements := make([]schedule.Placement, 0, len(in.Placements))
		for _, p := range in.Placements {
			placements = append(placements, schedule.Placement{
				TaskID:         p.TaskID,
				ScheduledStart: p.ScheduledStart,
				ScheduledEnd:   p.ScheduledEnd,
				Version:        p.Version,
			})
		}
		if err := scheduleOpsFor(a).Apply(placements); err != nil {
			return toolErrorResult(err, "apply failed"), scheduleApplyOut{}, nil
		}
		return textResult(fmt.Sprintf("applied %d placement(s)", len(placements))), scheduleApplyOut{Applied: len(placements)}, nil
	})
}
