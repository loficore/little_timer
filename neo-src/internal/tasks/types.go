// Package tasks 是任务树(顶层 task + 子任务)的用例层。
//
// 设计(issue #66):
//   - HTTP handler 只做 JSON 绑定与 tasks.Error → HTTP 状态码映射;
//   - 乐观锁(version 闸门)、三态字段语义集中在本包;
//   - Store 由 storage.TaskStore 满足,handler 不再 import internal/storage。
package tasks

import (
	"little-timer/internal/domain"
	"little-timer/internal/storage"
)

// Error 是任务域的类型化错误。Adapter 用 errors.As 映射成 HTTP 响应;
// Code 是稳定的、前端可依赖的字符串。
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// Is 让同 Code 的错误互相匹配(带 detail 的副本仍能被 errors.Is 命中哨兵)。
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && e.Code == t.Code
}

// 哨兵错误。UpdatePatch / UpdateSubtask 等规则方法返回这些。
var (
	// ErrVersionConflict 表示乐观锁 WHERE id=? AND version=? 命中 0 行
	// (402/409 语义):客户端持有的 version 已过期。
	ErrVersionConflict = &Error{Code: "version_conflict", Message: "version conflict"}
	// ErrNotFound 表示目标 task 不存在。
	ErrNotFound = &Error{Code: "tasks.not_found", Message: "task not found"}
	// ErrTitleRequired 表示任务 / 子任务标题为空。
	ErrTitleRequired = &Error{Code: "tasks.title_required", Message: "title required"}
	// ErrInvalidSubtaskStatus 表示子任务 status 不在 {active,done,archived}。
	ErrInvalidSubtaskStatus = &Error{
		Code:    "tasks.invalid_subtask_status",
		Message: "invalid status (allowed: active|done|archived)",
	}
	// ErrProjectNameRequired 表示项目名为空或超长。
	ErrProjectNameRequired = &Error{Code: "invalid_project", Message: "project name required"}
	// ErrProjectNameTaken 表示项目名与已有项目重名。
	ErrProjectNameTaken = &Error{Code: "project_name_taken", Message: "project name taken"}
	// ErrTagNameRequired 表示标签名为空或超长。
	ErrTagNameRequired = &Error{Code: "invalid_tag", Message: "tag name required"}
	// ErrTagNameTaken 表示标签名与已有标签重名（大小写不敏感）。
	ErrTagNameTaken = &Error{Code: "tag_name_taken", Message: "tag name taken"}
	// ErrBlockedByCycle 表示 blocked_by 非法（含自身/成环/引用不存在的任务）。
	ErrBlockedByCycle = &Error{Code: "blocked_by_cycle", Message: "blocked_by cannot contain cycle or self"}
	// ErrTaskBlocked 表示任务存在未完成 blocker，完成请求被拒（force 可跳过）。
	ErrTaskBlocked = &Error{Code: "task_blocked", Message: "task blocked"}
	// ErrRecurrenceOnSubtask 表示子任务不允许设置重复规则。
	ErrRecurrenceOnSubtask = &Error{Code: "recurrence_on_subtask", Message: "recurrence not allowed on subtask"}
	// ErrInvalidRecurrence 表示重复规则解析失败。
	ErrInvalidRecurrence = &Error{Code: "invalid_recurrence", Message: "invalid recurrence rule"}
)

// TaskBlockedError 是完成被未完成 blocker 拦截的具体错误：携带阻塞它的
// blocker id 列表。errors.Is(err, ErrTaskBlocked) 仍可命中哨兵。
type TaskBlockedError struct {
	BlockedBy []int64
}

func (e *TaskBlockedError) Error() string { return ErrTaskBlocked.Message }

// Code 返回稳定错误码 task_blocked。
func (e *TaskBlockedError) Code() string { return ErrTaskBlocked.Code }

// Is 让 errors.Is(err, ErrTaskBlocked) 按错误码匹配。
func (e *TaskBlockedError) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == ErrTaskBlocked.Code
}

// RecurrenceNext 是完成重复任务时生成下一实例的字段集合（storage 层定义）。
type RecurrenceNext = storage.RecurrenceNext

// Store 是本包依赖的持久化能力集合。storage.TaskStore 直接满足它。
type Store interface {
	CreateTask(title, source string) (int64, error)
	GetTask(id int64) (*domain.TaskRow, []domain.SubtaskRow, error)
	ListTasks(status string, parentID *int64, limit, offset int) ([]domain.TaskRow, error)
	ListTasksFiltered(f storage.TaskListFilter) ([]domain.TaskRow, error)
	ListSubtasks(taskID int64) ([]domain.SubtaskRow, error)
	ListSubtasksBatch(parentIDs []int64) (map[int64][]domain.SubtaskRow, error)
	UpdateTask(id int64, fields storage.TaskUpdateFields, version int64) error
	CompleteRecurringTask(id int64, fields storage.TaskUpdateFields, version int64, next *storage.RecurrenceNext) (nextID *int64, err error)
	CountSeries(seriesID int64) (int, error)
	SetSeriesID(id, seriesID int64) error
	DeleteTask(id int64, version int64) error
	CreateSubtask(taskID int64, title string, estMin int, dueDate *string, orderIndex int) (int64, error)
	UpdateSubtask(id int64, fields storage.SubtaskUpdateFields, version int64) error
	DeleteSubtask(id int64) error
	CreateProject(name, color string, orderIndex int64) (int64, error)
	GetProject(id int64) (*domain.Project, error)
	ListProjects(includeArchived bool) ([]domain.Project, error)
	UpdateProject(id int64, fields storage.ProjectUpdateFields, version int64) error
	DeleteProject(id, version int64) error
	ListTags() ([]domain.Tag, error)
	CreateTag(name, color string) (int64, error)
	GetTag(id int64) (*domain.Tag, error)
	DeleteTag(id, version int64) error
	EnsureTagNames(names []string) ([]int64, error)
	SetTaskTags(taskID int64, names []string) error
	GetTaskTags(taskID int64) ([]domain.Tag, error)
	ListTaskTagsBatch(taskIDs []int64) (map[int64][]domain.Tag, error)
	ListBlockedByEdges() (map[int64][]int64, error)
	GetTaskStatuses(ids []int64) (map[int64]domain.TaskStatus, error)
}

// UpdatePatch 是 PATCH /api/tasks/:id 的用例级入参。
//
// Clear* 标志区分"字段缺失(不动)"与"显式 null(置 NULL)":
// 指针为 nil 且 Clear 为 false 表示不改;Clear 为 true 表示置 NULL。
type UpdatePatch struct {
	Title               *string
	Notes               *string
	DueDate             *string
	ClearDueDate        bool
	Status              *domain.TaskStatus
	ParentID            *int64
	ClearParentID       bool
	ScheduledStart      *int64
	ClearScheduledStart bool
	ScheduledEnd        *int64
	ClearScheduledEnd   bool
	Pinned              *bool
	OrderIndex          *int64
	EstimatedMinutes    *int64
	// 评分/上下文标签
	PriorityScore  *int
	UrgencyScore   *int
	EnergyRequired *int
	ContextTag     *string
	// v13：项目 / 标签 / 依赖 / 重复
	ProjectID      *int64
	ClearProjectID bool
	Tags           *[]string
	ClearTags      bool
	BlockedBy      *[]int64
	ClearBlockedBy bool
	// Force 为 true 时跳过完成前的阻塞检查（强制完成）。
	Force                *bool
	RecurrenceRule       *string
	ClearRecurrenceRule  bool
	RecurrenceCount      *int
	RecurrenceUntil      *string
	ClearRecurrenceUntil bool
}

// UpdateResult 是 Update 的返回：更新后的任务行，以及（重复任务完成时）
// 生成的下一实例 id（未生成时为 nil）。
type UpdateResult struct {
	Task       domain.TaskRow
	NextTaskID *int64
}

// SubtaskInput 是 CreateSubtask 的入参。
type SubtaskInput struct {
	Title            string
	EstimatedMinutes int
	DueDate          *string
	OrderIndex       int
}

// SubtaskPatch 是 PATCH /api/tasks/:id/subtasks/:sub_id 的用例级入参。
type SubtaskPatch struct {
	Title            *string
	Status           *domain.SubtaskStatus
	EstimatedMinutes *int64
	OrderIndex       *int64
}

// CreateInput 是 Create 的入参:直接建一条任务。
type CreateInput struct {
	Title            string
	Notes            string
	Source           string
	ProjectID        *int64
	Tags             []string
	DueDate          *string
	ScheduledStart   *int64
	ScheduledEnd     *int64
	EstimatedMinutes int64
	PriorityScore    *int
	UrgencyScore     *int
	EnergyRequired   *int
	ContextTag       *string
	BlockedBy        []int64
	ParentID         *int64
	RecurrenceRule   string
	RecurrenceCount  int
	RecurrenceUntil  *string
}

// ListFilter 是 ListFiltered 的筛选条件。
type ListFilter struct {
	Status          string
	ParentID        *int64
	ProjectID       *int64
	Tag             string
	Query           string
	DueFrom         *string
	DueTo           *string
	ScheduledFrom   *int64
	ScheduledTo     *int64
	BlockedOnly     bool
	IncludeArchived bool
	Limit           int
	Offset          int
}

// TaskWithSubtasks 是列表项:task 本体 + 它的拆解步骤 + 项目/标签元数据。
type TaskWithSubtasks struct {
	Task     domain.TaskRow
	Subtasks []domain.SubtaskRow
	Project  *domain.Project
	Tags     []domain.Tag
}

// ScoresPatch 是 PATCH /api/tasks/:id/scores 的用例级入参。
//
// 全部 *T,nil 表示"不动"。context_tag 非枚举值由 operation 兜底为
// general。
type ScoresPatch struct {
	PriorityScore  *int
	UrgencyScore   *int
	EnergyRequired *int
	ContextTag     *string
}

// ScoreRangeError 表示某个评分字段越界。adapter 据此返回 400,并把
// Field / Value / Min / Max 原样回给客户端(前端可依赖的稳定 payload)。
type ScoreRangeError struct {
	Field string
	Value int
	Min   int
	Max   int
}

func (e *ScoreRangeError) Error() string { return "score out of range" }

// Code 返回稳定的错误码,与历史 HTTP 契约一致。
func (e *ScoreRangeError) Code() string { return "scores_out_of_range" }
