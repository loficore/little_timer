package tasks

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"little-timer/internal/domain"
	"little-timer/internal/recurrence"
	"little-timer/internal/storage"
)

// Operations 是任务树的用例层。
type Operations struct {
	store Store
	// loc 是重复任务日期推进所用时区；默认 Asia/Shanghai（UTC+8 回退）。
	loc *time.Location
}

// New 构造 Operations。
func New(store Store) *Operations {
	return &Operations{store: store, loc: defaultRecurrenceLocation()}
}

// List 返回指定筛选条件下的任务,逐条带上子任务。
//
// 列表也带子任务:子任务要能在卡片上看到、进编辑弹窗修改,
// 刷新页面后不能凭空消失。子任务用一次 ListSubtasksBatch 批量取回再按
// parent_id 分组,避免每条 task 一次 SQL 的 N+1(默认 limit=100 时从
// 101 次往返降到 2 次)。
func (o *Operations) List(status string, parentID *int64, limit, offset int) ([]TaskWithSubtasks, error) {
	return o.ListFiltered(ListFilter{
		Status:   status,
		ParentID: parentID,
		Limit:    limit,
		Offset:   offset,
	})
}

// ListFiltered 按筛选条件列出任务，逐条批量补齐子任务、项目与标签元数据
// （2~3 次批量查询，无 N+1）。
func (o *Operations) ListFiltered(f ListFilter) ([]TaskWithSubtasks, error) {
	rows, err := o.store.ListTasksFiltered(storage.TaskListFilter{
		Status:          f.Status,
		ParentID:        f.ParentID,
		ProjectID:       f.ProjectID,
		Tag:             f.Tag,
		Query:           f.Query,
		DueFrom:         f.DueFrom,
		DueTo:           f.DueTo,
		ScheduledFrom:   f.ScheduledFrom,
		ScheduledTo:     f.ScheduledTo,
		BlockedOnly:     f.BlockedOnly,
		IncludeArchived: f.IncludeArchived,
		Limit:           f.Limit,
		Offset:          f.Offset,
	})
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(rows))
	projectIDs := make(map[int64]bool)
	for i := range rows {
		ids[i] = rows[i].ID
		if rows[i].ProjectID != nil {
			projectIDs[*rows[i].ProjectID] = true
		}
	}
	subsByParent, err := o.store.ListSubtasksBatch(ids)
	if err != nil {
		return nil, err
	}
	tagsByTask, err := o.store.ListTaskTagsBatch(ids)
	if err != nil {
		return nil, err
	}
	projectsByID := make(map[int64]domain.Project, len(projectIDs))
	if len(projectIDs) > 0 {
		all, perr := o.store.ListProjects(true)
		if perr != nil {
			return nil, perr
		}
		for _, p := range all {
			if projectIDs[p.ID] {
				projectsByID[p.ID] = p
			}
		}
	}
	out := make([]TaskWithSubtasks, 0, len(rows))
	for i := range rows {
		item := TaskWithSubtasks{
			Task:     rows[i],
			Subtasks: subsByParent[rows[i].ID],
			Tags:     tagsByTask[rows[i].ID],
		}
		if rows[i].ProjectID != nil {
			if p, ok := projectsByID[*rows[i].ProjectID]; ok {
				p := p
				item.Project = &p
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// GetDetail 返回 task 本体 + 子任务 + 项目 + 标签；不存在 → ErrNotFound。
func (o *Operations) GetDetail(id int64) (TaskWithSubtasks, error) {
	task, subs, err := o.store.GetTask(id)
	if err != nil || task == nil {
		return TaskWithSubtasks{}, ErrNotFound
	}
	item := TaskWithSubtasks{Task: *task, Subtasks: subs}
	if task.ProjectID != nil {
		p, perr := o.store.GetProject(*task.ProjectID)
		if perr == nil && p != nil {
			item.Project = p
		} else if perr != nil && !errors.Is(perr, sql.ErrNoRows) {
			return TaskWithSubtasks{}, perr
		}
	}
	tags, err := o.store.GetTaskTags(id)
	if err != nil {
		return TaskWithSubtasks{}, err
	}
	item.Tags = tags
	return item, nil
}

// Get 返回 task 本体与子任务;不存在 → ErrNotFound。
//
// storage 的 GetTask 在无行时返回包装过的 ErrTaskQueryFailed(不是
// sql.ErrNoRows),且原有 HTTP 契约是"任何取不到都算 404",故这里统一
// 归为 ErrNotFound。
func (o *Operations) Get(id int64) (*domain.TaskRow, []domain.SubtaskRow, error) {
	task, subs, err := o.store.GetTask(id)
	if err != nil || task == nil {
		return nil, nil, ErrNotFound
	}
	return task, subs, nil
}

// validateTagNames 在写库前校验标签名：超长（> maxTagNameLen 个字符）
// → invalid_tag；空/纯空白名沿用 EnsureTagNames 行为跳过（不报错）。
func validateTagNames(names []string) error {
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if len([]rune(name)) > maxTagNameLen {
			return &Error{Code: "invalid_tag", Message: "tag name too long"}
		}
	}
	return nil
}

// Create 直接建一条任务,并一次性初始化所有提供的字段与标签关联。
func (o *Operations) Create(in CreateInput) (int64, error) {
	title := in.Title
	if strings.TrimSpace(title) == "" {
		return 0, ErrTitleRequired
	}
	if err := validateTagNames(in.Tags); err != nil {
		return 0, err
	}
	// 重复规则只允许顶层任务，且必须先经 recurrence.Parse 校验。
	recurrenceRule := strings.TrimSpace(in.RecurrenceRule)
	if recurrenceRule != "" {
		if in.ParentID != nil {
			return 0, ErrRecurrenceOnSubtask
		}
		parsedRule, rerr := recurrence.Parse(recurrenceRule)
		if rerr != nil {
			if !errors.Is(rerr, recurrence.ErrEmpty) {
				return 0, ErrInvalidRecurrence
			}
		} else if in.RecurrenceCount == 0 && parsedRule.Count > 0 {
			in.RecurrenceCount = parsedRule.Count
		}
	}
	for _, r := range []scoreRange{priorityScoreRange, urgencyScoreRange, energyRequiredRange} {
		var v *int
		switch r.field {
		case "priority_score":
			v = in.PriorityScore
		case "urgency_score":
			v = in.UrgencyScore
		case "energy_required":
			v = in.EnergyRequired
		}
		if err := checkScoreRange(r, v); err != nil {
			return 0, err
		}
	}
	// blocked_by 校验（存在性/去重；新建任务没有 id，不存在自依赖/成环）。
	if len(in.BlockedBy) > 0 {
		if err := o.validateBlockedBy(0, in.BlockedBy); err != nil {
			return 0, err
		}
	}
	source := in.Source
	if source == "" {
		source = "manual"
	}
	taskID, err := o.store.CreateTask(title, source)
	if err != nil {
		return 0, err
	}
	notes := in.Notes
	active := domain.TaskStatusActive
	fields := storage.TaskUpdateFields{
		Title:           &title,
		Notes:           &notes,
		Status:          &active,
		PriorityScore:   in.PriorityScore,
		UrgencyScore:    in.UrgencyScore,
		EnergyRequired:  in.EnergyRequired,
		ProjectID:       in.ProjectID,
		DueDate:         in.DueDate,
		ScheduledStart:  in.ScheduledStart,
		ScheduledEnd:    in.ScheduledEnd,
		BlockedBy:       nil,
		ParentID:        in.ParentID,
		RecurrenceRule:  nil,
		RecurrenceUntil: in.RecurrenceUntil,
	}
	if in.EstimatedMinutes > 0 {
		est := in.EstimatedMinutes
		fields.EstimatedMinutes = &est
	}
	if in.ContextTag != nil {
		tag := *in.ContextTag
		if !validContextTags[tag] {
			tag = "general"
		}
		fields.ContextTag = &tag
	}
	if in.BlockedBy != nil {
		b := dedupeInt64(in.BlockedBy)
		fields.BlockedBy = &b
	}
	if recurrenceRule != "" {
		r := recurrenceRule
		fields.RecurrenceRule = &r
	}
	if in.RecurrenceCount > 0 {
		c := in.RecurrenceCount
		fields.RecurrenceCount = &c
	}
	if err := o.store.UpdateTask(taskID, fields, 0); err != nil {
		return 0, mapStoreError(err)
	}
	if len(in.Tags) > 0 {
		if err := o.store.SetTaskTags(taskID, in.Tags); err != nil {
			return 0, err
		}
	}
	// 顶层重复任务：首实例的 series_id = 自身 id。
	if recurrenceRule != "" && in.ParentID == nil {
		if err := o.store.SetSeriesID(taskID, taskID); err != nil {
			return 0, err
		}
	}
	return taskID, nil
}

// dedupeInt64 保序去重。
func dedupeInt64(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, v := range ids {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// Update 按 patch 的指针语义更新任务,带乐观锁。
//
// 语义补充：
//   - blocked_by 非法（含自身/引用不存在/成环）→ ErrBlockedByCycle；
//   - 置 done 时存在未完成 blocker → ErrTaskBlocked（Force=true 跳过）；
//   - status 进入 done 时设置 completed_at，离开 done 时清空；
//   - ClearRecurrenceRule 同时清 recurrence_count=0 / recurrence_until=NULL；
//   - Tags 全量替换（含仅改标签时的版本乐观锁）。
func (o *Operations) Update(id int64, patch UpdatePatch, version int64) (UpdateResult, error) {
	if patch.Tags != nil {
		if err := validateTagNames(*patch.Tags); err != nil {
			return UpdateResult{}, err
		}
	}
	// 读取旧任务：用于 completed_at 迁移、子任务重复校验与 series_id 回填。
	// 读不到时交给后续 UpdateTask 报乐观锁冲突。
	var oldTask *domain.TaskRow
	if old, _, gerr := o.store.GetTask(id); gerr == nil && old != nil {
		oldTask = old
	}
	// 空白规则与 ClearRecurrenceRule 同义（同时清 count/until）；
	// 非空规则去掉首尾空白后再存储。
	if patch.RecurrenceRule != nil {
		trimmed := strings.TrimSpace(*patch.RecurrenceRule)
		if trimmed == "" {
			patch.RecurrenceRule = nil
			patch.ClearRecurrenceRule = true
		} else {
			patch.RecurrenceRule = &trimmed
		}
	}
	effectiveRule := effectiveRecurrenceRule(oldTask, patch)
	if strings.TrimSpace(effectiveRule) != "" {
		// 重复规则只允许顶层任务（生效后的 parent_id 必须为空）。
		if effectiveParentID(oldTask, patch) != nil {
			return UpdateResult{}, ErrRecurrenceOnSubtask
		}
		if patch.RecurrenceRule != nil {
			if _, rerr := recurrence.Parse(*patch.RecurrenceRule); rerr != nil {
				if !errors.Is(rerr, recurrence.ErrEmpty) {
					return UpdateResult{}, ErrInvalidRecurrence
				}
			}
		}
	}
	for _, r := range []scoreRange{priorityScoreRange, urgencyScoreRange, energyRequiredRange} {
		var v *int
		switch r.field {
		case "priority_score":
			v = patch.PriorityScore
		case "urgency_score":
			v = patch.UrgencyScore
		case "energy_required":
			v = patch.EnergyRequired
		}
		if err := checkScoreRange(r, v); err != nil {
			return UpdateResult{}, err
		}
	}
	if patch.BlockedBy != nil {
		if err := o.validateBlockedBy(id, *patch.BlockedBy); err != nil {
			return UpdateResult{}, err
		}
	}
	// 完成检查：置 done 且未 force 时，存在未完成 blocker → ErrTaskBlocked。
	// 必须在任何写库（含重复任务生成下一实例）之前执行。
	if patch.Status != nil && *patch.Status == domain.TaskStatusDone &&
		(patch.Force == nil || !*patch.Force) {
		unfinished, berr := o.checkBlockers(id, effectiveBlockedBy(oldTask, patch))
		if berr != nil {
			return UpdateResult{}, berr
		}
		if len(unfinished) > 0 {
			return UpdateResult{}, &TaskBlockedError{BlockedBy: unfinished}
		}
	}
	fields := storage.TaskUpdateFields{
		Notes:                patch.Notes,
		DueDate:              patch.DueDate,
		ClearDueDate:         patch.ClearDueDate,
		Status:               patch.Status,
		ParentID:             patch.ParentID,
		ClearParentID:        patch.ClearParentID,
		ScheduledStart:       patch.ScheduledStart,
		ClearScheduledStart:  patch.ClearScheduledStart,
		ScheduledEnd:         patch.ScheduledEnd,
		ClearScheduledEnd:    patch.ClearScheduledEnd,
		Pinned:               patch.Pinned,
		OrderIndex:           patch.OrderIndex,
		EstimatedMinutes:     patch.EstimatedMinutes,
		PriorityScore:        patch.PriorityScore,
		UrgencyScore:         patch.UrgencyScore,
		EnergyRequired:       patch.EnergyRequired,
		ProjectID:            patch.ProjectID,
		ClearProjectID:       patch.ClearProjectID,
		ClearBlockedBy:       patch.ClearBlockedBy,
		RecurrenceRule:       patch.RecurrenceRule,
		ClearRecurrenceRule:  patch.ClearRecurrenceRule,
		RecurrenceCount:      patch.RecurrenceCount,
		RecurrenceUntil:      patch.RecurrenceUntil,
		ClearRecurrenceUntil: patch.ClearRecurrenceUntil,
	}
	if patch.Title != nil && strings.TrimSpace(*patch.Title) != "" {
		title := *patch.Title
		fields.Title = &title
	}
	if patch.ContextTag != nil {
		tag := *patch.ContextTag
		if !validContextTags[tag] {
			tag = "general"
		}
		fields.ContextTag = &tag
	}
	if patch.BlockedBy != nil {
		deduped := dedupeInt64(*patch.BlockedBy)
		fields.BlockedBy = &deduped
	}
	if patch.ClearRecurrenceRule {
		zero := 0
		fields.RecurrenceCount = &zero
		fields.ClearRecurrenceUntil = true
	}
	// 顶层任务首次拥有非空规则且尚无 series_id 时回填为自身 id
	// （不覆盖已有 series_id；移除规则时也不清空 series_id）。
	if oldTask != nil && strings.TrimSpace(effectiveRule) != "" &&
		effectiveParentID(oldTask, patch) == nil && oldTask.RecurrenceSeriesID == nil {
		seriesID := id
		fields.RecurrenceSeriesID = &seriesID
	}
	tagsChanged := patch.Tags != nil || patch.ClearTags
	if tagsChanged {
		// 仅改标签时也要经过版本乐观锁并 bump version。
		fields.Touch = true
	}
	if patch.Status != nil && oldTask != nil {
		if *patch.Status == domain.TaskStatusDone && oldTask.Status != domain.TaskStatusDone {
			now := time.Now().UTC()
			fields.CompletedAt = &now
		} else if *patch.Status != domain.TaskStatusDone && oldTask.Status == domain.TaskStatusDone {
			fields.ClearCompletedAt = true
		}
	}
	// 重复任务完成路径：同一事务内把原实例置 done 并克隆下一实例。
	// Task 11 的 blocker 检查应插在此分支之前（同时覆盖普通完成与重复完成）。
	if patch.Status != nil && *patch.Status == domain.TaskStatusDone &&
		oldTask != nil && oldTask.Status != domain.TaskStatusDone &&
		oldTask.ParentID == nil && effectiveRule != "" {
		next, nerr := o.buildNextRecurrence(oldTask, patch)
		if nerr != nil {
			return UpdateResult{}, nerr
		}
		nextID, cerr := o.store.CompleteRecurringTask(id, fields, version, next)
		if cerr != nil {
			return UpdateResult{}, mapStoreError(cerr)
		}
		if tagsChanged {
			var names []string
			if patch.Tags != nil {
				names = *patch.Tags
			}
			if err := o.store.SetTaskTags(id, names); err != nil {
				return UpdateResult{}, err
			}
		}
		task, _, gerr := o.store.GetTask(id)
		if gerr != nil {
			return UpdateResult{}, gerr
		}
		if task == nil {
			return UpdateResult{}, ErrNotFound
		}
		return UpdateResult{Task: *task, NextTaskID: nextID}, nil
	}
	if err := o.store.UpdateTask(id, fields, version); err != nil {
		return UpdateResult{}, mapStoreError(err)
	}
	if tagsChanged {
		var names []string
		if patch.Tags != nil {
			names = *patch.Tags
		}
		if err := o.store.SetTaskTags(id, names); err != nil {
			return UpdateResult{}, err
		}
	}
	task, _, err := o.store.GetTask(id)
	if err != nil {
		return UpdateResult{}, err
	}
	if task == nil {
		return UpdateResult{}, ErrNotFound
	}
	return UpdateResult{Task: *task}, nil
}

// Delete 删除任务(级联子任务),带乐观锁。
func (o *Operations) Delete(id, version int64) error {
	if err := o.store.DeleteTask(id, version); err != nil {
		return mapStoreError(err)
	}
	return nil
}

// CreateSubtask 建一条子任务并回读完整行(含它自己的 version)。
func (o *Operations) CreateSubtask(taskID int64, in SubtaskInput) (domain.SubtaskRow, error) {
	if strings.TrimSpace(in.Title) == "" {
		return domain.SubtaskRow{}, ErrTitleRequired
	}
	subID, err := o.store.CreateSubtask(taskID, in.Title, in.EstimatedMinutes, in.DueDate, in.OrderIndex)
	if err != nil {
		return domain.SubtaskRow{}, err
	}
	_, subs, err := o.store.GetTask(taskID)
	if err != nil {
		return domain.SubtaskRow{}, err
	}
	for _, s := range subs {
		if s.ID == subID {
			return s, nil
		}
	}
	// 回读不到时退化返回最小行,保持 HTTP 契约(响应带 id 即可)。
	return domain.SubtaskRow{ID: subID, TaskID: taskID, Title: in.Title,
		Status: domain.SubtaskStatusActive, EstimatedMinutes: int64(in.EstimatedMinutes),
		OrderIndex: int64(in.OrderIndex)}, nil
}

// UpdateSubtask 更新子任务,带乐观锁。非法 status → ErrInvalidSubtaskStatus。
//
// 子任务本身是 tasks 行(带 parent_id 与 version),与 Update 同源同语义。
func (o *Operations) UpdateSubtask(id int64, patch SubtaskPatch, version int64) error {
	if patch.Status != nil && !domain.IsValidSubtaskStatus(*patch.Status) {
		return ErrInvalidSubtaskStatus
	}
	fields := storage.SubtaskUpdateFields{
		Title:            patch.Title,
		Status:           patch.Status,
		EstimatedMinutes: patch.EstimatedMinutes,
		OrderIndex:       patch.OrderIndex,
	}
	if err := o.store.UpdateSubtask(id, fields, version); err != nil {
		return mapStoreError(err)
	}
	return nil
}

// DeleteSubtask 删除一条子任务。
func (o *Operations) DeleteSubtask(id int64) error {
	return o.store.DeleteSubtask(id)
}

// mapStoreError 把 storage 的哨兵错误翻译成域错误,避免 storage 类型
// 泄漏到 adapter。
func mapStoreError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, storage.ErrVersionConflict) {
		return ErrVersionConflict
	}
	return err
}

// 评分字段的合法闭区间,与 tasks 表 CHECK 约束(migration v11)保持一致:
// operation 先校验,避免越界值触发 SQLite constraint → 500。
var (
	priorityScoreRange  = scoreRange{"priority_score", 1, 5}
	urgencyScoreRange   = scoreRange{"urgency_score", 1, 10}
	energyRequiredRange = scoreRange{"energy_required", 1, 3}
)

// scoreRange 描述一个整数评分的合法闭区间 [min,max]。
type scoreRange struct {
	field string
	min   int
	max   int
}

// validContextTags 是 5 维调度评分 context_tag 的白名单;其他值落到
// general 以保证后续规则引擎判定可预测。
var validContextTags = map[string]bool{
	"写作": true, "编码": true, "沟通": true, "学习": true, "杂事": true, "general": true,
}

// checkScoreRange 校验非 nil 的指针值是否落在 [min,max]。
func checkScoreRange(r scoreRange, v *int) error {
	if v == nil {
		return nil
	}
	if *v < r.min || *v > r.max {
		return &ScoreRangeError{Field: r.field, Value: *v, Min: r.min, Max: r.max}
	}
	return nil
}

// PatchScores 部分更新 5 维评分,带乐观锁。
//
// 越界 → *ScoreRangeError;版本不符 → ErrVersionConflict。
func (o *Operations) PatchScores(id int64, patch ScoresPatch, version int64) (domain.TaskRow, error) {
	for _, r := range []scoreRange{priorityScoreRange, urgencyScoreRange, energyRequiredRange} {
		var v *int
		switch r.field {
		case "priority_score":
			v = patch.PriorityScore
		case "urgency_score":
			v = patch.UrgencyScore
		case "energy_required":
			v = patch.EnergyRequired
		}
		if err := checkScoreRange(r, v); err != nil {
			return domain.TaskRow{}, err
		}
	}
	fields := storage.TaskUpdateFields{
		PriorityScore:  patch.PriorityScore,
		UrgencyScore:   patch.UrgencyScore,
		EnergyRequired: patch.EnergyRequired,
	}
	if patch.ContextTag != nil {
		if !validContextTags[*patch.ContextTag] {
			// 非枚举值 → 兜底 general。
			general := "general"
			fields.ContextTag = &general
		} else {
			fields.ContextTag = patch.ContextTag
		}
	}
	if err := o.store.UpdateTask(id, fields, version); err != nil {
		return domain.TaskRow{}, mapStoreError(err)
	}
	task, _, err := o.store.GetTask(id)
	if err != nil {
		return domain.TaskRow{}, err
	}
	if task == nil {
		return domain.TaskRow{}, ErrNotFound
	}
	return *task, nil
}
