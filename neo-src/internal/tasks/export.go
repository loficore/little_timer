package tasks

import (
	"time"

	"little-timer/internal/domain"
	"little-timer/internal/storage"
)

// ExportVersion 是导出 JSON 的结构版本号。
const ExportVersion = 1

// ExportPayload 是 GET /api/tasks/export?format=json 的响应体，也是
// JSON 导入接受的输入结构。
type ExportPayload struct {
	Version    int              `json:"version"`
	ExportedAt string           `json:"exported_at"`
	Projects   []domain.Project `json:"projects"`
	Tags       []domain.Tag     `json:"tags"`
	Tasks      []ExportTask     `json:"tasks"`
}

// ExportTask 是导出/导入时的一条任务（顶层或子任务）。
//
// 导入时 ID/Version 被忽略；BlockedBy 因引用源库 id 同样被忽略。
type ExportTask struct {
	ID               int64        `json:"id"`
	Title            string       `json:"title"`
	Notes            string       `json:"notes,omitempty"`
	Status           string       `json:"status"`
	DueDate          *string      `json:"due_date,omitempty"`
	ScheduledStart   *int64       `json:"scheduled_start,omitempty"`
	ScheduledEnd     *int64       `json:"scheduled_end,omitempty"`
	EstimatedMinutes int64        `json:"estimated_minutes"`
	PriorityScore    int          `json:"priority_score"`
	UrgencyScore     int          `json:"urgency_score"`
	EnergyRequired   int          `json:"energy_required"`
	ContextTag       string       `json:"context_tag"`
	BlockedBy        []int64      `json:"blocked_by,omitempty"`
	ProjectName      string       `json:"project_name,omitempty"`
	TagNames         []string     `json:"tag_names,omitempty"`
	RecurrenceRule   string       `json:"recurrence_rule,omitempty"`
	RecurrenceCount  int          `json:"recurrence_count,omitempty"`
	RecurrenceUntil  *string      `json:"recurrence_until,omitempty"`
	Subtasks         []ExportTask `json:"subtasks,omitempty"`
}

// ExportJSON 导出全部项目、标签与任务树（含归档任务与子任务）。
func (o *Operations) ExportJSON() (ExportPayload, error) {
	projects, err := o.store.ListProjects(true)
	if err != nil {
		return ExportPayload{}, err
	}
	if projects == nil {
		projects = []domain.Project{}
	}
	tags, err := o.store.ListTags()
	if err != nil {
		return ExportPayload{}, err
	}
	if tags == nil {
		tags = []domain.Tag{}
	}

	projectNames := make(map[int64]string, len(projects))
	for _, p := range projects {
		projectNames[p.ID] = p.Name
	}

	// 分页拉取全部顶层任务（含归档）。ListTasksFiltered 的上限为 1000。
	const pageSize = 1000
	var rows []domain.TaskRow
	for offset := 0; ; offset += pageSize {
		page, lerr := o.store.ListTasksFiltered(storage.TaskListFilter{
			IncludeArchived: true,
			Limit:           pageSize,
			Offset:          offset,
		})
		if lerr != nil {
			return ExportPayload{}, lerr
		}
		rows = append(rows, page...)
		if len(page) < pageSize {
			break
		}
	}

	ids := make([]int64, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	subsByParent, err := o.store.ListSubtasksBatch(ids)
	if err != nil {
		return ExportPayload{}, err
	}
	tagsByTask, err := o.store.ListTaskTagsBatch(ids)
	if err != nil {
		return ExportPayload{}, err
	}

	payload := ExportPayload{
		Version:    ExportVersion,
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		Projects:   projects,
		Tags:       tags,
		Tasks:      make([]ExportTask, 0, len(rows)),
	}
	for i := range rows {
		row := &rows[i]
		et := ExportTask{
			ID:               row.ID,
			Title:            row.Title,
			Notes:            row.Notes,
			Status:           string(row.Status),
			DueDate:          row.DueDate,
			ScheduledStart:   row.ScheduledStart,
			ScheduledEnd:     row.ScheduledEnd,
			EstimatedMinutes: row.EstimatedMinutes,
			PriorityScore:    row.PriorityScore,
			UrgencyScore:     row.UrgencyScore,
			EnergyRequired:   row.EnergyRequired,
			ContextTag:       row.ContextTag,
			BlockedBy:        row.BlockedBy,
			RecurrenceRule:   row.RecurrenceRule,
			RecurrenceCount:  row.RecurrenceCount,
			RecurrenceUntil:  row.RecurrenceUntil,
		}
		if row.ProjectID != nil {
			et.ProjectName = projectNames[*row.ProjectID]
		}
		for _, tg := range tagsByTask[row.ID] {
			et.TagNames = append(et.TagNames, tg.Name)
		}
		for _, s := range subsByParent[row.ID] {
			et.Subtasks = append(et.Subtasks, ExportTask{
				ID:               s.ID,
				Title:            s.Title,
				Status:           string(s.Status),
				EstimatedMinutes: s.EstimatedMinutes,
			})
		}
		payload.Tasks = append(payload.Tasks, et)
	}
	return payload, nil
}
