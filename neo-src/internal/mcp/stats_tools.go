package mcp

import (
	"context"
	"errors"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	httpapp "little-timer/internal/http/app"
	"little-timer/internal/stats"
	"little-timer/internal/tasks"
)

// ---- 习惯 / 统计工具输入输出 ----

// HabitDTO 是习惯列表出参形状。
type HabitDTO struct {
	ID          int64  `json:"id"`
	SetID       int64  `json:"set_id"`
	Name        string `json:"name"`
	GoalSeconds int64  `json:"goal_seconds"`
	Color       string `json:"color"`
	Wallpaper   string `json:"wallpaper"`
}

type habitListOut struct {
	Habits []HabitDTO `json:"habits"`
}

type statsTasksIn struct {
	From string `json:"from,omitempty" jsonschema:"start date inclusive (YYYY-MM-DD), default 29 days ago"`
	To   string `json:"to,omitempty" jsonschema:"end date inclusive (YYYY-MM-DD), default today"`
}

type statsFocusIn struct {
	From    string `json:"from,omitempty" jsonschema:"start date inclusive (YYYY-MM-DD), default 29 days ago"`
	To      string `json:"to,omitempty" jsonschema:"end date inclusive (YYYY-MM-DD), default today"`
	GroupBy string `json:"group_by,omitempty" jsonschema:"group by: task (default), project or day"`
}

// statsLocation 按 settings 的时区偏移（UTC 小时数，默认 8）构造时区。
func statsLocation(a *httpapp.App) *time.Location {
	offset := int8(8)
	if a != nil && a.Settings != nil {
		offset = a.Settings.Config().Basic.Timezone
	}
	return time.FixedZone("", int(offset)*3600)
}

// statsRange 解析 from/to 日期（YYYY-MM-DD，按 loc 时区），缺省为近 30 天
// （含今天）。返回的 [from, to) 以 to 次日 00:00 为右开边界。
func statsRange(from, to string, loc *time.Location) (time.Time, time.Time, error) {
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	fromDate := today.AddDate(0, 0, -29)
	toDate := today

	if from != "" {
		t, err := time.ParseInLocation("2006-01-02", from, loc)
		if err != nil {
			return time.Time{}, time.Time{}, errors.New("invalid from")
		}
		fromDate = t
	}
	if to != "" {
		t, err := time.ParseInLocation("2006-01-02", to, loc)
		if err != nil {
			return time.Time{}, time.Time{}, errors.New("invalid to")
		}
		toDate = t
	}
	if fromDate.After(toDate) {
		return time.Time{}, time.Time{}, errors.New("invalid date range")
	}
	return fromDate, toDate.AddDate(0, 0, 1), nil
}

// registerHabitTools 注册习惯只读工具。
func registerHabitTools(s *sdk.Server, a *httpapp.App) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "habit_list",
		Description: "List habits (up to 100) with goal duration and color.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in noArgsIn) (*sdk.CallToolResult, habitListOut, error) {
		rows, err := a.Habits.ListHabits(nil, 100, 0)
		if err != nil {
			return toolErrorResult(err, "list failed"), habitListOut{}, nil
		}
		out := habitListOut{Habits: make([]HabitDTO, 0, len(rows))}
		for _, r := range rows {
			out.Habits = append(out.Habits, HabitDTO{
				ID:          r.ID,
				SetID:       r.SetID,
				Name:        r.Name,
				GoalSeconds: r.GoalSeconds,
				Color:       r.Color,
				Wallpaper:   r.Wallpaper,
			})
		}
		return textResult(fmt.Sprintf("found %d habit(s)", len(out.Habits))), out, nil
	})
}

// registerStatsTools 注册待办与专注统计工具。
func registerStatsTools(s *sdk.Server, a *httpapp.App) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "stats_tasks",
		Description: "Query todo statistics (created/completed counts, completion by day, by project and by tag) for a date range.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in statsTasksIn) (*sdk.CallToolResult, stats.TaskStats, error) {
		loc := statsLocation(a)
		from, to, err := statsRange(in.From, in.To, loc)
		if err != nil {
			return toolErrorResult(&tasks.Error{Code: "invalid_date_range", Message: err.Error()}, ""), stats.TaskStats{}, nil
		}
		out, err := stats.QueryTaskStats(a.SQLite.DB(), from, to, loc)
		if err != nil {
			return toolErrorResult(err, "stats query failed"), stats.TaskStats{}, nil
		}
		summary := fmt.Sprintf("created %d, completed %d, overdue open %d",
			out.Created, out.Completed, out.OverdueOpen)
		return textResult(summary), out, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "stats_focus",
		Description: "Query focus time statistics for a date range, grouped by task (default), project or day.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in statsFocusIn) (*sdk.CallToolResult, stats.FocusStats, error) {
		groupBy := in.GroupBy
		if groupBy == "" {
			groupBy = "task"
		}
		switch groupBy {
		case "task", "project", "day":
		default:
			return toolErrorResult(&tasks.Error{Code: "invalid_group_by", Message: "invalid group_by"}, ""), stats.FocusStats{}, nil
		}
		loc := statsLocation(a)
		from, to, err := statsRange(in.From, in.To, loc)
		if err != nil {
			return toolErrorResult(&tasks.Error{Code: "invalid_date_range", Message: err.Error()}, ""), stats.FocusStats{}, nil
		}
		out, err := stats.QueryFocusStats(a.SQLite.DB(), from, to, groupBy)
		if err != nil {
			if errors.Is(err, stats.ErrInvalidGroupBy) {
				return toolErrorResult(&tasks.Error{Code: "invalid_group_by", Message: "invalid group_by"}, ""), stats.FocusStats{}, nil
			}
			return toolErrorResult(err, "stats query failed"), stats.FocusStats{}, nil
		}
		summary := fmt.Sprintf("focus total %ds across %d group(s)", out.TotalSeconds, len(out.Entries))
		return textResult(summary), out, nil
	})
}
