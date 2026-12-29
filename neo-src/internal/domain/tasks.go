package domain

import "time"

// TaskStatus 是任务的生命周期状态。
type TaskStatus string

const (
	TaskStatusInbox    TaskStatus = "inbox"
	TaskStatusActive   TaskStatus = "active"
	TaskStatusDone     TaskStatus = "done"
	TaskStatusArchived TaskStatus = "archived"
)

// SubtaskStatus 是子任务执行状态。
// 字面值与 tasks.status CHECK 约束对齐(同列复用),子任务仅用 active/done/archived 三态
// —— 待办/完成/跳过。CHECK 约束见 internal/storage/migration.go。
type SubtaskStatus string

const (
	SubtaskStatusActive   SubtaskStatus = "active"
	SubtaskStatusDone     SubtaskStatus = "done"
	SubtaskStatusArchived SubtaskStatus = "archived"
)

// IsValidSubtaskStatus 检查 s 是否是 SubtaskStatus 合法值。CHECK 约束只接受
// inbox/active/done/archived 四个值;子任务语义限定到 active/done/archived。
func IsValidSubtaskStatus(s SubtaskStatus) bool {
	switch s {
	case SubtaskStatusActive, SubtaskStatusDone, SubtaskStatusArchived:
		return true
	}
	return false
}

// TaskRow 是一行 `tasks`。自引用:parent_id 为 NULL 表示顶层任务。
type TaskRow struct {
	ID               int64      `json:"id"`
	ParentID         *int64     `json:"parent_id,omitempty"`
	Title            string     `json:"title"`
	Notes            string     `json:"notes,omitempty"`
	Status           TaskStatus `json:"status"`
	DueDate          *string    `json:"due_date,omitempty"`
	ScheduledStart   *int64     `json:"scheduled_start,omitempty"`
	ScheduledEnd     *int64     `json:"scheduled_end,omitempty"`
	Pinned           bool       `json:"pinned"`
	EstimatedMinutes int64      `json:"estimated_minutes"`
	OrderIndex       int64      `json:"order_index"`
	Source           string     `json:"source"`
	// v11:乐观锁版本号,server 在每次 UpdateTask 时 ++;int64 与 DB INTEGER 对齐。
	Version int64 `json:"version"`
	// v11:5 维调度评分(见 scheduler 设计 §3.1)。blocked_by 由用户显式标,
	// 其它 4 维由用户/外部 Agent 填写。omitempty 让空切片不出现在 JSON 里。
	PriorityScore  int        `json:"priority_score"`
	UrgencyScore   int        `json:"urgency_score"`
	EnergyRequired int        `json:"energy_required"`
	ContextTag     string     `json:"context_tag"`
	BlockedBy      []int64    `json:"blocked_by,omitempty"`
	ProjectID      *int64     `json:"project_id,omitempty"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	// v13:重复任务规则。
	RecurrenceRule     string    `json:"recurrence_rule"`
	RecurrenceCount    int       `json:"recurrence_count"`
	RecurrenceUntil    *string   `json:"recurrence_until,omitempty"`
	RecurrenceSeriesID *int64    `json:"recurrence_series_id,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// SubtaskRow 是一行 `task_subtasks` 语义的 tasks 子任务(通过 parent_id 关联)。
type SubtaskRow struct {
	ID               int64         `json:"id"`
	TaskID           int64         `json:"task_id"`
	Title            string        `json:"title"`
	Status           SubtaskStatus `json:"status"`
	EstimatedMinutes int64         `json:"estimated_minutes"`
	OrderIndex       int64         `json:"order_index"`
	// Version 是子任务行自己的乐观锁版本（子任务是 parent_id 非空的 tasks 行）。
	// 前端 PATCH/DELETE 必须带它，不能用父任务的 version。
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
}

// IsValidTaskStatus 报告字符串是否为合法任务状态。
func IsValidTaskStatus(s string) bool {
	switch TaskStatus(s) {
	case TaskStatusInbox, TaskStatusActive, TaskStatusDone, TaskStatusArchived:
		return true
	}
	return false
}
