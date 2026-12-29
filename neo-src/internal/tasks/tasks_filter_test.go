package tasks

import (
	"errors"
	"sort"
	"strings"
	"testing"

	"little-timer/internal/domain"
)

func strPtr(s string) *string { return &s }
func i64Ptr(v int64) *int64   { return &v }
func intPtr(v int) *int       { return &v }

func idsOf(rows []TaskWithSubtasks) []int64 {
	out := make([]int64, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Task.ID)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func sameIDs(got, want []int64) bool {
	if len(got) != len(want) {
		return false
	}
	s := append([]int64(nil), want...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	for i := range s {
		if got[i] != s[i] {
			return false
		}
	}
	return true
}

// TestListFiltered_ProjectTagQueryDatesBlocked 覆盖项目/标签/关键词/日期/阻塞/
// include_archived/分页筛选，以及返回项带 project 与 tags。
func TestListFiltered_ProjectTagQueryDatesBlocked(t *testing.T) {
	ops := New(newStore(t))

	p1, err := ops.CreateProject(ProjectInput{Name: "工作"})
	if err != nil {
		t.Fatalf("create project p1: %v", err)
	}
	p2, err := ops.CreateProject(ProjectInput{Name: "生活"})
	if err != nil {
		t.Fatalf("create project p2: %v", err)
	}
	p3, err := ops.CreateProject(ProjectInput{Name: "第三"})
	if err != nil {
		t.Fatalf("create project p3: %v", err)
	}

	start1, end1 := int64(1000), int64(1600)
	start2, end2 := int64(2000), int64(2600)
	t1, err := ops.Create(CreateInput{
		Title: "Alpha report", ProjectID: &p1, Tags: []string{"urgent"},
		DueDate: strPtr("2026-01-05"), ScheduledStart: &start1, ScheduledEnd: &end1,
	})
	if err != nil {
		t.Fatalf("create t1: %v", err)
	}
	t2, err := ops.Create(CreateInput{
		Title: "Beta 100% done", ProjectID: &p1, Tags: []string{"home"},
		DueDate: strPtr("2026-01-10"), ScheduledStart: &start2, ScheduledEnd: &end2,
	})
	if err != nil {
		t.Fatalf("create t2: %v", err)
	}
	start3 := int64(3000)
	t3, err := ops.Create(CreateInput{
		Title: "foo_bar", ProjectID: &p2, Tags: []string{"home"},
		DueDate: strPtr("2026-02-01"), ScheduledStart: &start3,
	})
	if err != nil {
		t.Fatalf("create t3: %v", err)
	}
	// 标题不含下划线：用于证明 q 的 `_` 被转义为字面量而非单字符通配符。
	t4, err := ops.Create(CreateInput{
		Title: "fooxbar", ProjectID: &p3, Tags: []string{"urgent"},
	})
	if err != nil {
		t.Fatalf("create t4: %v", err)
	}
	tBlocked, err := ops.Create(CreateInput{
		Title: "Blocked one", BlockedBy: []int64{t1},
	})
	if err != nil {
		t.Fatalf("create tBlocked: %v", err)
	}
	tArchived, err := ops.Create(CreateInput{
		Title: "Archived one", ProjectID: &p2,
	})
	if err != nil {
		t.Fatalf("create tArchived: %v", err)
	}
	archived := domain.TaskStatusArchived
	if _, err := ops.Update(tArchived, UpdatePatch{Status: &archived}, getRow(t, ops, tArchived).Version); err != nil {
		t.Fatalf("archive: %v", err)
	}

	// 项目筛选
	rows, err := ops.ListFiltered(ListFilter{ProjectID: &p1})
	if err != nil {
		t.Fatalf("filter project: %v", err)
	}
	if !sameIDs(idsOf(rows), []int64{t1, t2}) {
		t.Fatalf("project filter ids=%v, want [%d %d]", idsOf(rows), t1, t2)
	}
	// 返回项带 project 与 tags 元数据。
	foundMeta := false
	for _, r := range rows {
		if r.Task.ID == t1 {
			if r.Project == nil || r.Project.ID != p1 || r.Project.Name != "工作" {
				t.Errorf("task %d project=%+v, want p1 工作", t1, r.Project)
			}
			if len(r.Tags) != 1 || r.Tags[0].Name != "urgent" {
				t.Errorf("task %d tags=%+v, want [urgent]", t1, r.Tags)
			}
			foundMeta = true
		}
	}
	if !foundMeta {
		t.Fatalf("filtered rows missing task %d", t1)
	}

	// 标签筛选（名称大小写不敏感）
	rows, err = ops.ListFiltered(ListFilter{Tag: "URGENT"})
	if err != nil {
		t.Fatalf("filter tag: %v", err)
	}
	if !sameIDs(idsOf(rows), []int64{t1, t4}) {
		t.Fatalf("tag filter ids=%v, want [%d %d]", idsOf(rows), t1, t4)
	}

	// 关键词筛选（title/notes LIKE，大小写不敏感）
	rows, err = ops.ListFiltered(ListFilter{Query: "ALPHA"})
	if err != nil {
		t.Fatalf("filter query: %v", err)
	}
	if !sameIDs(idsOf(rows), []int64{t1}) {
		t.Fatalf("query alpha ids=%v, want [%d]", idsOf(rows), t1)
	}
	// `%` 必须被转义为字面量。
	rows, err = ops.ListFiltered(ListFilter{Query: "100%"})
	if err != nil {
		t.Fatalf("filter query percent: %v", err)
	}
	if !sameIDs(idsOf(rows), []int64{t2}) {
		t.Fatalf("query 100%% ids=%v, want [%d]", idsOf(rows), t2)
	}
	// `_` 必须被转义为字面量（不应匹配 fooxbar）。
	rows, err = ops.ListFiltered(ListFilter{Query: "foo_bar"})
	if err != nil {
		t.Fatalf("filter query underscore: %v", err)
	}
	if !sameIDs(idsOf(rows), []int64{t3}) {
		t.Fatalf("query foo_bar ids=%v, want [%d]", idsOf(rows), t3)
	}

	// 截止日期范围
	rows, err = ops.ListFiltered(ListFilter{DueFrom: strPtr("2026-01-08"), DueTo: strPtr("2026-02-01")})
	if err != nil {
		t.Fatalf("filter due range: %v", err)
	}
	if !sameIDs(idsOf(rows), []int64{t2, t3}) {
		t.Fatalf("due range ids=%v, want [%d %d]", idsOf(rows), t2, t3)
	}

	// 排期范围
	from, to := int64(1500), int64(2500)
	rows, err = ops.ListFiltered(ListFilter{ScheduledFrom: &from, ScheduledTo: &to})
	if err != nil {
		t.Fatalf("filter scheduled range: %v", err)
	}
	if !sameIDs(idsOf(rows), []int64{t2}) {
		t.Fatalf("scheduled range ids=%v, want [%d]", idsOf(rows), t2)
	}

	// 阻塞筛选：存在未完成 blocker
	rows, err = ops.ListFiltered(ListFilter{BlockedOnly: true})
	if err != nil {
		t.Fatalf("filter blocked: %v", err)
	}
	if !sameIDs(idsOf(rows), []int64{tBlocked}) {
		t.Fatalf("blocked ids=%v, want [%d]", idsOf(rows), tBlocked)
	}
	// blocker 完成后不再算 blocked。
	done := domain.TaskStatusDone
	if _, err := ops.Update(t1, UpdatePatch{Status: &done}, getRow(t, ops, t1).Version); err != nil {
		t.Fatalf("complete blocker: %v", err)
	}
	rows, err = ops.ListFiltered(ListFilter{BlockedOnly: true})
	if err != nil {
		t.Fatalf("filter blocked after done: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("blocked after blocker done=%v, want empty", idsOf(rows))
	}

	// include_archived：默认隐藏，显式包含后可见。
	all, err := ops.ListFiltered(ListFilter{})
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	for _, r := range all {
		if r.Task.ID == tArchived {
			t.Fatalf("默认列表不应包含 archived 任务 %d", tArchived)
		}
	}
	if len(all) != 5 {
		t.Fatalf("默认列表数量=%d, want 5", len(all))
	}
	withArchived, err := ops.ListFiltered(ListFilter{IncludeArchived: true})
	if err != nil {
		t.Fatalf("list include archived: %v", err)
	}
	foundArchived := false
	for _, r := range withArchived {
		if r.Task.ID == tArchived {
			foundArchived = true
		}
	}
	if !foundArchived || len(withArchived) != 6 {
		t.Fatalf("include_archived 应包含 archived 任务, got len=%d found=%v", len(withArchived), foundArchived)
	}

	// 分页
	seen := map[int64]bool{}
	for _, off := range []int{0, 2, 4} {
		page, err := ops.ListFiltered(ListFilter{Limit: 2, Offset: off})
		if err != nil {
			t.Fatalf("page offset=%d: %v", off, err)
		}
		wantLen := 2
		if off == 4 {
			wantLen = 1
		}
		if len(page) != wantLen {
			t.Fatalf("offset=%d len=%d, want %d", off, len(page), wantLen)
		}
		for _, r := range page {
			if seen[r.Task.ID] {
				t.Fatalf("分页重复返回任务 %d", r.Task.ID)
			}
			seen[r.Task.ID] = true
		}
	}
	if len(seen) != 5 {
		t.Fatalf("分页并集=%d, want 5", len(seen))
	}
}

// TestCreateTask_FullFields 创建时所有扩展字段落库并可回读；返回的 version
// 可直接用于后续 PATCH；越界评分被拒为 scores_out_of_range。
func TestCreateTask_FullFields(t *testing.T) {
	store := newStore(t)
	ops := New(store)

	projectID, err := ops.CreateProject(ProjectInput{Name: "工作"})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	blocker := mustCreate(t, ops, "blocker")

	id, err := ops.Create(CreateInput{
		Title:            "Full",
		Notes:            "note",
		ProjectID:        &projectID,
		Tags:             []string{"work", "home"},
		DueDate:          strPtr("2026-03-01"),
		ScheduledStart:   i64Ptr(1000),
		ScheduledEnd:     i64Ptr(4600),
		EstimatedMinutes: 90,
		PriorityScore:    intPtr(4),
		UrgencyScore:     intPtr(7),
		EnergyRequired:   intPtr(2),
		ContextTag:       strPtr("编码"),
		BlockedBy:        []int64{blocker},
		RecurrenceRule:   "FREQ=WEEKLY;BYDAY=MO",
		RecurrenceCount:  3,
		RecurrenceUntil:  strPtr("2026-12-31"),
	})
	if err != nil {
		t.Fatalf("create full: %v", err)
	}

	row, _, err := ops.Get(id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if row.Title != "Full" || row.Notes != "note" {
		t.Errorf("title/notes=%q/%q", row.Title, row.Notes)
	}
	if row.ProjectID == nil || *row.ProjectID != projectID {
		t.Errorf("project_id=%v, want %d", row.ProjectID, projectID)
	}
	if row.DueDate == nil || *row.DueDate != "2026-03-01" {
		t.Errorf("due_date=%v", row.DueDate)
	}
	if row.ScheduledStart == nil || *row.ScheduledStart != 1000 || row.ScheduledEnd == nil || *row.ScheduledEnd != 4600 {
		t.Errorf("scheduled=%v/%v, want 1000/4600", row.ScheduledStart, row.ScheduledEnd)
	}
	if row.EstimatedMinutes != 90 {
		t.Errorf("estimated_minutes=%d, want 90", row.EstimatedMinutes)
	}
	if row.PriorityScore != 4 || row.UrgencyScore != 7 || row.EnergyRequired != 2 {
		t.Errorf("scores=%d/%d/%d, want 4/7/2", row.PriorityScore, row.UrgencyScore, row.EnergyRequired)
	}
	if row.ContextTag != "编码" {
		t.Errorf("context_tag=%q, want 编码", row.ContextTag)
	}
	if len(row.BlockedBy) != 1 || row.BlockedBy[0] != blocker {
		t.Errorf("blocked_by=%v, want [%d]", row.BlockedBy, blocker)
	}
	if row.RecurrenceRule != "FREQ=WEEKLY;BYDAY=MO" || row.RecurrenceCount != 3 {
		t.Errorf("recurrence=%q count=%d", row.RecurrenceRule, row.RecurrenceCount)
	}
	if row.RecurrenceUntil == nil || *row.RecurrenceUntil != "2026-12-31" {
		t.Errorf("recurrence_until=%v", row.RecurrenceUntil)
	}

	tags, err := store.GetTaskTags(id)
	if err != nil {
		t.Fatalf("get task tags: %v", err)
	}
	if len(tags) != 2 {
		t.Fatalf("tags=%+v, want 2", tags)
	}

	// 返回的 version 可直接用于 PATCH。
	title := "Updated"
	res, err := ops.Update(id, UpdatePatch{Title: &title}, row.Version)
	if err != nil {
		t.Fatalf("update with created version %d: %v", row.Version, err)
	}
	if res.Task.Title != "Updated" {
		t.Errorf("title=%q, want Updated", res.Task.Title)
	}
	if res.Task.Version != row.Version+1 {
		t.Errorf("version=%d, want %d", res.Task.Version, row.Version+1)
	}

	// 越界评分 → *ScoreRangeError(scores_out_of_range)。
	_, err = ops.Create(CreateInput{Title: "bad score", PriorityScore: intPtr(9)})
	var re *ScoreRangeError
	if !errors.As(err, &re) || re.Code() != "scores_out_of_range" {
		t.Fatalf("score out of range err=%v, want ScoreRangeError", err)
	}
}

// TestUpdateTask_ClearFields 显式清空 project/tags/blocked_by/recurrence 生效。
func TestUpdateTask_ClearFields(t *testing.T) {
	store := newStore(t)
	ops := New(store)

	projectID, err := ops.CreateProject(ProjectInput{Name: "工作"})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	blocker := mustCreate(t, ops, "blocker")
	id, err := ops.Create(CreateInput{
		Title:           "t",
		ProjectID:       &projectID,
		Tags:            []string{"work"},
		BlockedBy:       []int64{blocker},
		RecurrenceRule:  "FREQ=DAILY",
		RecurrenceCount: 5,
		RecurrenceUntil: strPtr("2026-12-31"),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	res, err := ops.Update(id, UpdatePatch{
		ClearProjectID:      true,
		ClearTags:           true,
		ClearBlockedBy:      true,
		ClearRecurrenceRule: true,
	}, getRow(t, ops, id).Version)
	if err != nil {
		t.Fatalf("clear update: %v", err)
	}
	if res.Task.ProjectID != nil {
		t.Errorf("project_id=%v, want nil", res.Task.ProjectID)
	}
	if len(res.Task.BlockedBy) != 0 {
		t.Errorf("blocked_by=%v, want empty", res.Task.BlockedBy)
	}
	if res.Task.RecurrenceRule != "" || res.Task.RecurrenceCount != 0 || res.Task.RecurrenceUntil != nil {
		t.Errorf("recurrence = %q/%d/%v, want cleared",
			res.Task.RecurrenceRule, res.Task.RecurrenceCount, res.Task.RecurrenceUntil)
	}
	tags, err := store.GetTaskTags(id)
	if err != nil {
		t.Fatalf("get tags: %v", err)
	}
	if len(tags) != 0 {
		t.Fatalf("tags=%+v, want empty", tags)
	}
}

// TestUpdateTask_CompletedAtTransitions active→done 设置 completed_at；
// done→active 清空；再次 done 重新设置。
func TestUpdateTask_CompletedAtTransitions(t *testing.T) {
	ops := New(newStore(t))
	id := mustCreate(t, ops, "t")

	if row := getRow(t, ops, id); row.CompletedAt != nil {
		t.Fatalf("新建任务 completed_at=%v, want nil", row.CompletedAt)
	}

	done := domain.TaskStatusDone
	res, err := ops.Update(id, UpdatePatch{Status: &done}, getRow(t, ops, id).Version)
	if err != nil {
		t.Fatalf("set done: %v", err)
	}
	if res.Task.Status != domain.TaskStatusDone {
		t.Errorf("status=%q, want done", res.Task.Status)
	}
	if res.Task.CompletedAt == nil {
		t.Fatalf("done 后 completed_at 应为非空")
	}

	active := domain.TaskStatusActive
	res, err = ops.Update(id, UpdatePatch{Status: &active}, res.Task.Version)
	if err != nil {
		t.Fatalf("set active: %v", err)
	}
	if res.Task.CompletedAt != nil {
		t.Fatalf("离开 done 后 completed_at=%v, want nil", res.Task.CompletedAt)
	}

	res, err = ops.Update(id, UpdatePatch{Status: &done}, res.Task.Version)
	if err != nil {
		t.Fatalf("set done again: %v", err)
	}
	if res.Task.CompletedAt == nil {
		t.Fatalf("再次 done 后 completed_at 应为非空")
	}
}

// TestCreateUpdateTask_InvalidTagName 超长标签名在写库前被拒为 invalid_tag；
// Create 不产生任务；Update 不落任何字段、不 bump version。
func TestCreateUpdateTask_InvalidTagName(t *testing.T) {
	store := newStore(t)
	ops := New(store)
	longName := strings.Repeat("长", maxTagNameLen+1)

	// Create：拒绝且不创建任务/标签。
	id, err := ops.Create(CreateInput{Title: "t", Tags: []string{"ok", longName}})
	var de *Error
	if !errors.As(err, &de) || de.Code != "invalid_tag" {
		t.Fatalf("create long tag err=%v, want invalid_tag", err)
	}
	if id != 0 {
		t.Fatalf("create returned id=%d, want 0", id)
	}
	rows, lerr := ops.ListFiltered(ListFilter{})
	if lerr != nil {
		t.Fatalf("list: %v", lerr)
	}
	if len(rows) != 0 {
		t.Fatalf("rejected create left %d task(s)", len(rows))
	}
	tags, terr := store.ListTags()
	if terr != nil {
		t.Fatalf("list tags: %v", terr)
	}
	if len(tags) != 0 {
		t.Fatalf("rejected create left tags: %+v", tags)
	}

	// Update：其他字段 + 超长标签一起提交 → 整体被拒，任务不变。
	taskID := mustCreate(t, ops, "orig")
	before := getRow(t, ops, taskID)
	title := "changed"
	newTags := []string{longName}
	projectID, err := ops.CreateProject(ProjectInput{Name: "工作"})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	_, err = ops.Update(taskID, UpdatePatch{
		Title:     &title,
		ProjectID: &projectID,
		Tags:      &newTags,
	}, before.Version)
	if !errors.As(err, &de) || de.Code != "invalid_tag" {
		t.Fatalf("update long tag err=%v, want invalid_tag", err)
	}
	after := getRow(t, ops, taskID)
	if after.Title != "orig" || after.ProjectID != nil || after.Version != before.Version {
		t.Fatalf("partial update applied: before=%+v after=%+v", before, after)
	}
	gotTags, err := store.GetTaskTags(taskID)
	if err != nil {
		t.Fatalf("get tags: %v", err)
	}
	if len(gotTags) != 0 {
		t.Fatalf("tags=%+v, want empty", gotTags)
	}

	// 空/空白标签名沿用 EnsureTagNames 行为：跳过不报错。
	if _, err := ops.Create(CreateInput{Title: "ok", Tags: []string{"", "   "}}); err != nil {
		t.Fatalf("blank tag names should be skipped, got %v", err)
	}
}

// TestUpdateTask_BlockedBySelfRejected blocked_by 含自身 → blocked_by_cycle。
func TestUpdateTask_BlockedBySelfRejected(t *testing.T) {
	ops := New(newStore(t))
	id := mustCreate(t, ops, "t")
	other := mustCreate(t, ops, "other")

	bad := []int64{id, other}
	_, err := ops.Update(id, UpdatePatch{BlockedBy: &bad}, getRow(t, ops, id).Version)
	if !errors.Is(err, ErrBlockedByCycle) {
		t.Fatalf("err=%v, want ErrBlockedByCycle", err)
	}
	var de *Error
	if !errors.As(err, &de) || de.Code != "blocked_by_cycle" {
		t.Fatalf("err=%v, want code blocked_by_cycle", err)
	}
	if row := getRow(t, ops, id); len(row.BlockedBy) != 0 {
		t.Fatalf("blocked_by should stay empty, got %v", row.BlockedBy)
	}
}
