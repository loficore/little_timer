package mcp

import (
	"context"
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"little-timer/internal/domain"
	httpapp "little-timer/internal/http/app"
	"little-timer/internal/tasks"
	"little-timer/internal/timer"
)

// ---- 计时工具输入输出 ----

type timerStateOut struct {
	SessionID        *int64 `json:"session_id,omitempty"`
	HabitID          *int64 `json:"habit_id,omitempty"`
	Mode             string `json:"mode"`
	IsRunning        bool   `json:"is_running"`
	IsPaused         bool   `json:"is_paused"`
	IsFinished       bool   `json:"is_finished"`
	ElapsedSeconds   int64  `json:"elapsed_seconds"`
	RemainingSeconds int64  `json:"remaining_seconds"`
	InRest           bool   `json:"in_rest"`
}

type timerStartIn struct {
	TaskID       *int64 `json:"task_id,omitempty" jsonschema:"optional task id to associate the session with"`
	HabitID      *int64 `json:"habit_id,omitempty" jsonschema:"optional habit id to associate the session with"`
	Mode         string `json:"mode,omitempty" jsonschema:"timer mode: stopwatch (default) or countdown"`
	WorkDuration int64  `json:"work_duration,omitempty" jsonschema:"countdown work duration in seconds (default 1500)"`
	RestDuration int64  `json:"rest_duration,omitempty" jsonschema:"countdown rest duration in seconds"`
	LoopCount    int64  `json:"loop_count,omitempty" jsonschema:"countdown loop count"`
}

type timerStartOut struct {
	Status    string `json:"status"`
	HabitID   *int64 `json:"habit_id,omitempty"`
	SessionID int64  `json:"session_id"`
}

type timerActionOut struct {
	Status string `json:"status"`
}

type timerFinishOut struct {
	Status         string `json:"status"`
	ElapsedSeconds int64  `json:"elapsed_seconds"`
	SessionID      *int64 `json:"session_id,omitempty"`
}

func timerModeKey(m domain.ModeEnum) string {
	if m == domain.CountdownMode {
		return "countdown"
	}
	return "stopwatch"
}

// registerTimerTools 注册计时器状态与操作工具。
func registerTimerTools(s *sdk.Server, a *httpapp.App) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "timer_state",
		Description: "Get the current timer progress: active session, mode, running/paused/finished flags and elapsed/remaining seconds.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in noArgsIn) (*sdk.CallToolResult, timerStateOut, error) {
		a.Lock()
		defer a.Unlock()
		res := a.Timer.Progress()
		out := timerStateOut{
			SessionID:        res.SessionID,
			HabitID:          res.HabitID,
			Mode:             timerModeKey(res.Mode),
			IsRunning:        res.IsRunning,
			IsPaused:         res.IsPaused,
			IsFinished:       res.IsFinished,
			ElapsedSeconds:   res.ElapsedSeconds,
			RemainingSeconds: res.RemainingSeconds,
			InRest:           res.InRest,
		}
		summary := fmt.Sprintf("timer %s: elapsed %ds", out.Mode, out.ElapsedSeconds)
		if out.IsPaused {
			summary += " (paused)"
		}
		return textResult(summary), out, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "timer_start",
		Description: "Start a timer session, optionally associated with a task or habit and optionally in countdown mode.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in timerStartIn) (*sdk.CallToolResult, timerStartOut, error) {
		if in.TaskID != nil {
			if _, _, err := a.SQLite.Tasks().GetTask(*in.TaskID); err != nil {
				return toolErrorResult(&tasks.Error{
					Code:    tasks.ErrNotFound.Code,
					Message: "task not found",
				}, ""), timerStartOut{}, nil
			}
		}
		a.Lock()
		res, err := a.Timer.Start(timer.StartInput{
			HabitID:      in.HabitID,
			TaskID:       in.TaskID,
			Mode:         in.Mode,
			WorkDuration: in.WorkDuration,
			RestDuration: in.RestDuration,
			LoopCount:    in.LoopCount,
		})
		a.Unlock()
		if err != nil {
			return toolErrorResult(err, "start failed"), timerStartOut{}, nil
		}
		out := timerStartOut{
			Status:    res.Status,
			HabitID:   res.HabitID,
			SessionID: res.SessionID,
		}
		return textResult(fmt.Sprintf("timer %s (session #%d)", out.Status, out.SessionID)), out, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "timer_pause",
		Description: "Pause the current timer session and persist its progress.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in noArgsIn) (*sdk.CallToolResult, timerActionOut, error) {
		a.Lock()
		a.Timer.Pause()
		a.Unlock()
		return textResult("timer paused"), timerActionOut{Status: "paused"}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "timer_resume",
		Description: "Resume a paused timer session (continues the same session).",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in noArgsIn) (*sdk.CallToolResult, timerStartOut, error) {
		a.Lock()
		res, err := a.Timer.Start(timer.StartInput{})
		a.Unlock()
		if err != nil {
			return toolErrorResult(err, "resume failed"), timerStartOut{}, nil
		}
		out := timerStartOut{
			Status:    res.Status,
			HabitID:   res.HabitID,
			SessionID: res.SessionID,
		}
		return textResult(fmt.Sprintf("timer %s (session #%d)", out.Status, out.SessionID)), out, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "timer_finish",
		Description: "Finish the current timer session and record its elapsed time.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in noArgsIn) (*sdk.CallToolResult, timerFinishOut, error) {
		a.Lock()
		res, err := a.Timer.Finish()
		a.Unlock()
		if err != nil {
			return toolErrorResult(err, "finish failed"), timerFinishOut{}, nil
		}
		out := timerFinishOut{
			Status:         res.Status,
			ElapsedSeconds: res.ElapsedSeconds,
			SessionID:      res.SessionID,
		}
		return textResult(fmt.Sprintf("timer %s: elapsed %ds", out.Status, out.ElapsedSeconds)), out, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "timer_reset",
		Description: "Reset the timer: clear the active session and restore the clock to its initial state.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in noArgsIn) (*sdk.CallToolResult, timerActionOut, error) {
		a.Lock()
		a.Timer.Reset()
		a.Unlock()
		return textResult("timer reset"), timerActionOut{Status: "reset"}, nil
	})
}
