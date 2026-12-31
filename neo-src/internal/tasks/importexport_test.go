package tasks

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"little-timer/internal/domain"
)

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func findExportTask(list []ExportTask, id int64) *ExportTask {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// TestExportJSON_FullGraph：项目/标签/子任务/重复字段全部出现在导出，
// ExportJSON 可再 Import 往返计数一致。
func TestExportJSON_FullGraph(t *testing.T) {
	ops := New(newStore(t))

	pid, err := ops.CreateProject(ProjectInput{Name: "工作", Color: "#112233", OrderIndex: 1})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	blockerID := mustCreate(t, ops, "前置任务")

	taskID, err := ops.Create(CreateInput{
		Title:            "重构",
		Notes:            "说明",
		Source:           "manual",
		ProjectID:        &pid,
		Tags:             []string{"urgent", "后端"},
		DueDate:          strPtr("2026-12-31"),
		ScheduledStart:   i64Ptr(1000),
		ScheduledEnd:     i64Ptr(1600),
		EstimatedMinutes: 90,
		PriorityScore:    intPtr(4),
		UrgencyScore:     intPtr(7),
		EnergyRequired:   intPtr(2),
		ContextTag:       strPtr("编码"),
		BlockedBy:        []int64{blockerID},
		RecurrenceRule:   "FREQ=WEEKLY;BYDAY=MO",
		RecurrenceCount:  3,
		RecurrenceUntil:  strPtr("2027-01-31"),
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	subID, err := ops.Create(CreateInput{
		Title:            "子任务A",
		Source:           "manual",
		ParentID:         &taskID,
		EstimatedMinutes: 15,
	})
	if err != nil {
		t.Fatalf("create subtask: %v", err)
	}

	payload, err := ops.ExportJSON()
	if err != nil {
		t.Fatalf("ExportJSON: %v", err)
	}
	if payload.Version != 1 {
		t.Errorf("version=%d, want 1", payload.Version)
	}
	if payload.ExportedAt == "" {
		t.Errorf("exported_at empty")
	}
	if len(payload.Projects) != 1 || payload.Projects[0].Name != "工作" {
		t.Errorf("projects=%+v", payload.Projects)
	}
	if len(payload.Tags) != 2 {
		t.Errorf("tags=%+v, want 2", payload.Tags)
	}
	if len(payload.Tasks) != 2 {
		t.Fatalf("tasks=%d, want 2", len(payload.Tasks))
	}

	got := findExportTask(payload.Tasks, taskID)
	if got == nil {
		t.Fatalf("exported task id=%d missing: %+v", taskID, payload.Tasks)
	}
	if got.Title != "重构" || got.Notes != "说明" || got.Status != string(domain.TaskStatusActive) {
		t.Errorf("task basic fields=%+v", got)
	}
	if got.DueDate == nil || *got.DueDate != "2026-12-31" {
		t.Errorf("due_date=%v", got.DueDate)
	}
	if got.ScheduledStart == nil || *got.ScheduledStart != 1000 ||
		got.ScheduledEnd == nil || *got.ScheduledEnd != 1600 {
		t.Errorf("scheduled=%v/%v", got.ScheduledStart, got.ScheduledEnd)
	}
	if got.EstimatedMinutes != 90 {
		t.Errorf("estimated_minutes=%d", got.EstimatedMinutes)
	}
	if got.PriorityScore != 4 || got.UrgencyScore != 7 || got.EnergyRequired != 2 {
		t.Errorf("scores=%d/%d/%d", got.PriorityScore, got.UrgencyScore, got.EnergyRequired)
	}
	if got.ContextTag != "编码" {
		t.Errorf("context_tag=%q", got.ContextTag)
	}
	if len(got.BlockedBy) != 1 || got.BlockedBy[0] != blockerID {
		t.Errorf("blocked_by=%v, want [%d]", got.BlockedBy, blockerID)
	}
	if got.ProjectName != "工作" {
		t.Errorf("project_name=%q", got.ProjectName)
	}
	if !containsString(got.TagNames, "urgent") || !containsString(got.TagNames, "后端") {
		t.Errorf("tag_names=%v", got.TagNames)
	}
	if got.RecurrenceRule != "FREQ=WEEKLY;BYDAY=MO" || got.RecurrenceCount != 3 ||
		got.RecurrenceUntil == nil || *got.RecurrenceUntil != "2027-01-31" {
		t.Errorf("recurrence rule=%q count=%d until=%v",
			got.RecurrenceRule, got.RecurrenceCount, got.RecurrenceUntil)
	}
	if len(got.Subtasks) != 1 || got.Subtasks[0].ID != subID ||
		got.Subtasks[0].Title != "子任务A" || got.Subtasks[0].EstimatedMinutes != 15 {
		t.Errorf("subtasks=%+v", got.Subtasks)
	}

	// 往返：导出 JSON 再导入新库，计数与其他字段保持一致。
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	ops2 := New(newStore(t))
	res, err := ops2.Import("json", raw)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("import errors=%+v", res.Errors)
	}
	if res.CreatedTasks != 2 || res.CreatedSubtasks != 1 ||
		res.CreatedProjects != 1 || res.CreatedTags != 2 {
		t.Fatalf("import counts=%+v", res)
	}

	payload2, err := ops2.ExportJSON()
	if err != nil {
		t.Fatalf("ExportJSON after import: %v", err)
	}
	if len(payload2.Projects) != len(payload.Projects) ||
		len(payload2.Tags) != len(payload.Tags) ||
		len(payload2.Tasks) != len(payload.Tasks) {
		t.Fatalf("round-trip counts: projects=%d tags=%d tasks=%d",
			len(payload2.Projects), len(payload2.Tags), len(payload2.Tasks))
	}
	var round *ExportTask
	for i := range payload2.Tasks {
		if payload2.Tasks[i].Title == "重构" {
			round = &payload2.Tasks[i]
		}
	}
	if round == nil {
		t.Fatalf("round-trip task 重构 missing: %+v", payload2.Tasks)
	}
	if round.ProjectName != "工作" || !containsString(round.TagNames, "urgent") ||
		!containsString(round.TagNames, "后端") {
		t.Errorf("round-trip meta: project=%q tags=%v", round.ProjectName, round.TagNames)
	}
	if len(round.Subtasks) != 1 || round.Subtasks[0].Title != "子任务A" {
		t.Errorf("round-trip subtasks=%+v", round.Subtasks)
	}
	if round.RecurrenceRule != "FREQ=WEEKLY;BYDAY=MO" || round.RecurrenceCount != 3 ||
		round.RecurrenceUntil == nil || *round.RecurrenceUntil != "2027-01-31" {
		t.Errorf("round-trip recurrence=%q/%d/%v",
			round.RecurrenceRule, round.RecurrenceCount, round.RecurrenceUntil)
	}
	// 导入忽略 blocked_by（跨库 id 无意义）。
	if len(round.BlockedBy) != 0 {
		t.Errorf("round-trip blocked_by=%v, want empty (dropped on import)", round.BlockedBy)
	}
	// 导入任务 source=import。
	rows, err := ops2.ListFiltered(ListFilter{IncludeArchived: true})
	if err != nil {
		t.Fatalf("list after import: %v", err)
	}
	for _, r := range rows {
		if r.Task.Source != "import" {
			t.Errorf("imported task %q source=%q, want import", r.Task.Title, r.Task.Source)
		}
	}
}

// TestExportMarkdown_Format：Markdown 导出格式与行内标记。
func TestExportMarkdown_Format(t *testing.T) {
	ops := New(newStore(t))
	pid, err := ops.CreateProject(ProjectInput{Name: "工作"})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if _, err := ops.Create(CreateInput{
		Title:            "标题",
		Tags:             []string{"tag"},
		ProjectID:        &pid,
		DueDate:          strPtr("2026-12-31"),
		EstimatedMinutes: 30,
	}); err != nil {
		t.Fatalf("create task: %v", err)
	}

	md, err := ops.ExportMarkdown()
	if err != nil {
		t.Fatalf("ExportMarkdown: %v", err)
	}
	want := "- [ ] 标题 #tag @project:工作 @due:2026-12-31 @est:30\n"
	if md != want {
		t.Fatalf("markdown=%q, want %q", md, want)
	}
}

// TestImportMarkdown_PartialErrors：有效行保留，空标题行产生带 line 的逐条错误。
func TestImportMarkdown_PartialErrors(t *testing.T) {
	ops := New(newStore(t))
	data := "- [ ] 有效任务\n- [ ]   \n- [ ] 另一个有效任务\n"
	res, err := ops.Import("markdown", []byte(data))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.CreatedTasks != 2 {
		t.Errorf("created_tasks=%d, want 2", res.CreatedTasks)
	}
	if len(res.Errors) == 0 {
		t.Fatalf("errors empty, want at least one")
	}
	found := false
	for _, e := range res.Errors {
		if e.Line == 2 && e.Message != "" {
			found = true
		}
	}
	if !found {
		t.Errorf("errors=%+v, want error on line 2", res.Errors)
	}
	rows, err := ops.ListFiltered(ListFilter{IncludeArchived: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 2 {
		t.Errorf("persisted tasks=%d, want 2", len(rows))
	}
}

// TestImportMarkdown_CreatesProjectAndTags：缺失项目/标签自动创建并关联。
func TestImportMarkdown_CreatesProjectAndTags(t *testing.T) {
	ops := New(newStore(t))
	data := "- [ ] 任务 #tag1 #tag2 @project:工作\n"
	res, err := ops.Import("markdown", []byte(data))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("errors=%+v", res.Errors)
	}
	if res.CreatedTasks != 1 || res.CreatedProjects != 1 || res.CreatedTags != 2 {
		t.Fatalf("result=%+v", res)
	}

	payload, err := ops.ExportJSON()
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if len(payload.Projects) != 1 || payload.Projects[0].Name != "工作" {
		t.Errorf("projects=%+v", payload.Projects)
	}
	if len(payload.Tags) != 2 {
		t.Errorf("tags=%+v", payload.Tags)
	}
	if len(payload.Tasks) != 1 {
		t.Fatalf("tasks=%+v", payload.Tasks)
	}
	got := payload.Tasks[0]
	if got.Title != "任务" {
		t.Errorf("title=%q", got.Title)
	}
	if got.ProjectName != "工作" {
		t.Errorf("project_name=%q", got.ProjectName)
	}
	if len(got.TagNames) != 2 || !containsString(got.TagNames, "tag1") ||
		!containsString(got.TagNames, "tag2") {
		t.Errorf("tag_names=%v", got.TagNames)
	}

	// 同名项目/标签再次导入应复用而非重复创建。
	res2, err := ops.Import("markdown", []byte("- [ ] 任务2 #tag1 @project:工作\n"))
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if res2.CreatedProjects != 0 || res2.CreatedTags != 0 {
		t.Errorf("second import should reuse: %+v", res2)
	}
}

// TestImportJSON_SetsDoneCompletedAt：JSON status=done 导入为 done 且设置 completed_at。
func TestImportJSON_SetsDoneCompletedAt(t *testing.T) {
	ops := New(newStore(t))
	raw := `{"version":1,"exported_at":"","projects":[],"tags":[],"tasks":[` +
		`{"id":99,"title":"已完成","status":"done","project_name":"工作","tag_names":["t"]}]}`
	res, err := ops.Import("json", []byte(raw))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("errors=%+v", res.Errors)
	}
	if res.CreatedTasks != 1 || res.CreatedProjects != 1 || res.CreatedTags != 1 {
		t.Fatalf("result=%+v", res)
	}

	rows, err := ops.ListFiltered(ListFilter{IncludeArchived: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("tasks=%d, want 1", len(rows))
	}
	row := rows[0].Task
	if row.Status != domain.TaskStatusDone {
		t.Errorf("status=%q, want done", row.Status)
	}
	if row.CompletedAt == nil {
		t.Errorf("completed_at nil, want set")
	}
	if row.Source != "import" {
		t.Errorf("source=%q, want import", row.Source)
	}
	if row.ID == 99 {
		t.Errorf("import must ignore JSON id")
	}
}

// TestImport_TooLarge：超过 5000 行拒绝导入。
func TestImport_TooLarge(t *testing.T) {
	ops := New(newStore(t))
	data := strings.Repeat("- [ ] 任务\n", 5001)
	_, err := ops.Import("markdown", []byte(data))
	if err == nil {
		t.Fatalf("expected error for >5000 lines")
	}
	var de *Error
	if !errors.As(err, &de) || de.Code != "import_too_large" {
		t.Fatalf("err=%v, want code import_too_large", err)
	}
}
