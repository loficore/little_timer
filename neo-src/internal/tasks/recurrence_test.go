package tasks

import (
	"errors"
	"testing"
	"time"

	"little-timer/internal/domain"
	"little-timer/internal/storage"
)

// testLoc 返回测试用的固定时区（Asia/Shanghai，失败则回退 UTC+8）。
func testLoc(t *testing.T) *time.Location {
	t.Helper()
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.FixedZone("", 8*3600)
}

// newRecurringOps 建一个带显式时区的 Operations 及其底层 store。
func newRecurringOps(t *testing.T) (*Operations, *storage.TaskStore) {
	t.Helper()
	store := newStore(t)
	ops := New(store)
	ops.SetLocation(testLoc(t))
	return ops, store
}

// TestCompleteRecurring_DailySpawnsNext: due=2026-01-01、FREQ=DAILY，
// 完成后原任务 done、生成新 active 实例 due=2026-01-02，同 series，next_task_id 非空。
func TestCompleteRecurring_DailySpawnsNext(t *testing.T) {
	ops, _ := newRecurringOps(t)

	id, err := ops.Create(CreateInput{
		Title:          "daily",
		DueDate:        strPtr("2026-01-01"),
		RecurrenceRule: "FREQ=DAILY",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	old := getRow(t, ops, id)
	if old.RecurrenceSeriesID == nil || *old.RecurrenceSeriesID != id {
		t.Fatalf("series_id=%v, want %d", old.RecurrenceSeriesID, id)
	}

	done := domain.TaskStatusDone
	res, err := ops.Update(id, UpdatePatch{Status: &done}, old.Version)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if res.Task.Status != domain.TaskStatusDone {
		t.Errorf("status=%q, want done", res.Task.Status)
	}
	if res.Task.CompletedAt == nil {
		t.Error("completed_at=nil, want non-nil")
	}
	if res.NextTaskID == nil {
		t.Fatal("next_task_id=nil, want non-nil")
	}

	next := getRow(t, ops, *res.NextTaskID)
	if next.ID == id {
		t.Errorf("next id=%d, want a new row", next.ID)
	}
	if next.Status != domain.TaskStatusActive {
		t.Errorf("next status=%q, want active", next.Status)
	}
	if next.DueDate == nil || *next.DueDate != "2026-01-02" {
		t.Errorf("next due_date=%v, want 2026-01-02", next.DueDate)
	}
	if next.RecurrenceSeriesID == nil || *next.RecurrenceSeriesID != id {
		t.Errorf("next series_id=%v, want %d", next.RecurrenceSeriesID, id)
	}
	if next.RecurrenceRule != "FREQ=DAILY" {
		t.Errorf("next rule=%q, want FREQ=DAILY", next.RecurrenceRule)
	}
	if next.Title != "daily" {
		t.Errorf("next title=%q, want daily", next.Title)
	}
	if next.Version != 0 {
		t.Errorf("next version=%d, want 0", next.Version)
	}
	if next.CompletedAt != nil {
		t.Errorf("next completed_at=%v, want nil", next.CompletedAt)
	}
	if next.ParentID != nil {
		t.Errorf("next parent_id=%v, want nil", next.ParentID)
	}
}

// TestCompleteRecurring_KeepsScheduledDuration: 09:00-10:00 排期推进到次日同时段，保持时长。
func TestCompleteRecurring_KeepsScheduledDuration(t *testing.T) {
	ops, _ := newRecurringOps(t)
	loc := testLoc(t)

	start := time.Date(2026, 3, 1, 9, 0, 0, 0, loc).Unix()
	end := time.Date(2026, 3, 1, 10, 0, 0, 0, loc).Unix()
	id, err := ops.Create(CreateInput{
		Title:            "scheduled",
		ScheduledStart:   &start,
		ScheduledEnd:     &end,
		RecurrenceRule:   "FREQ=DAILY",
		EstimatedMinutes: 60,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	done := domain.TaskStatusDone
	res, err := ops.Update(id, UpdatePatch{Status: &done}, getRow(t, ops, id).Version)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if res.NextTaskID == nil {
		t.Fatal("next_task_id=nil, want non-nil")
	}
	next := getRow(t, ops, *res.NextTaskID)

	wantStart := time.Date(2026, 3, 2, 9, 0, 0, 0, loc).Unix()
	wantEnd := time.Date(2026, 3, 2, 10, 0, 0, 0, loc).Unix()
	if next.ScheduledStart == nil || *next.ScheduledStart != wantStart {
		t.Errorf("next scheduled_start=%v, want %d", next.ScheduledStart, wantStart)
	}
	if next.ScheduledEnd == nil || *next.ScheduledEnd != wantEnd {
		t.Errorf("next scheduled_end=%v, want %d", next.ScheduledEnd, wantEnd)
	}
}

// TestCompleteRecurring_CountStops: COUNT=2 时第 1 次生成，第 2 次不生成。
func TestCompleteRecurring_CountStops(t *testing.T) {
	ops, store := newRecurringOps(t)
	done := domain.TaskStatusDone

	id, err := ops.Create(CreateInput{
		Title:           "counted",
		DueDate:         strPtr("2026-01-01"),
		RecurrenceRule:  "FREQ=DAILY",
		RecurrenceCount: 2,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	res1, err := ops.Update(id, UpdatePatch{Status: &done}, getRow(t, ops, id).Version)
	if err != nil {
		t.Fatalf("first complete: %v", err)
	}
	if res1.NextTaskID == nil {
		t.Fatal("first complete: next_task_id=nil, want non-nil")
	}

	next := getRow(t, ops, *res1.NextTaskID)
	res2, err := ops.Update(next.ID, UpdatePatch{Status: &done}, next.Version)
	if err != nil {
		t.Fatalf("second complete: %v", err)
	}
	if res2.NextTaskID != nil {
		t.Errorf("second complete: next_task_id=%d, want nil (count reached)", *res2.NextTaskID)
	}

	cnt, err := store.CountSeries(id)
	if err != nil {
		t.Fatalf("count series: %v", err)
	}
	if cnt != 2 {
		t.Errorf("series count=%d, want 2", cnt)
	}
}

// TestCompleteRecurring_UntilStops: 下一次日期超过 UNTIL 时不再生成。
func TestCompleteRecurring_UntilStops(t *testing.T) {
	t.Run("rule UNTIL", func(t *testing.T) {
		ops, store := newRecurringOps(t)
		done := domain.TaskStatusDone

		id, err := ops.Create(CreateInput{
			Title:          "until",
			DueDate:        strPtr("2026-01-01"),
			RecurrenceRule: "FREQ=DAILY;UNTIL=2026-01-02",
		})
		if err != nil {
			t.Fatalf("create: %v", err)
		}

		res1, err := ops.Update(id, UpdatePatch{Status: &done}, getRow(t, ops, id).Version)
		if err != nil {
			t.Fatalf("first complete: %v", err)
		}
		if res1.NextTaskID == nil {
			t.Fatal("first complete: next_task_id=nil, want non-nil (2026-01-02 allowed)")
		}
		next := getRow(t, ops, *res1.NextTaskID)
		if next.DueDate == nil || *next.DueDate != "2026-01-02" {
			t.Errorf("next due_date=%v, want 2026-01-02", next.DueDate)
		}

		res2, err := ops.Update(next.ID, UpdatePatch{Status: &done}, next.Version)
		if err != nil {
			t.Fatalf("second complete: %v", err)
		}
		if res2.NextTaskID != nil {
			t.Errorf("second complete: next_task_id=%d, want nil (past UNTIL)", *res2.NextTaskID)
		}
		cnt, err := store.CountSeries(id)
		if err != nil {
			t.Fatalf("count series: %v", err)
		}
		if cnt != 2 {
			t.Errorf("series count=%d, want 2", cnt)
		}
	})

	t.Run("recurrence_until column", func(t *testing.T) {
		ops, _ := newRecurringOps(t)
		done := domain.TaskStatusDone

		id, err := ops.Create(CreateInput{
			Title:           "until column",
			DueDate:         strPtr("2026-01-01"),
			RecurrenceRule:  "FREQ=DAILY",
			RecurrenceUntil: strPtr("2026-01-01"),
		})
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		res, err := ops.Update(id, UpdatePatch{Status: &done}, getRow(t, ops, id).Version)
		if err != nil {
			t.Fatalf("complete: %v", err)
		}
		if res.NextTaskID != nil {
			t.Errorf("next_task_id=%d, want nil (past recurrence_until)", *res.NextTaskID)
		}
	})
}

// TestCompleteRecurring_CopiesTagsAndProject: 下一实例拷贝标签、项目、备注、评分、阻塞等字段。
func TestCompleteRecurring_CopiesTagsAndProject(t *testing.T) {
	ops, store := newRecurringOps(t)

	projectID, err := ops.CreateProject(ProjectInput{Name: "工作"})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	blocker := mustCreate(t, ops, "blocker")
	id, err := ops.Create(CreateInput{
		Title:            "clone",
		Notes:            "details",
		ProjectID:        &projectID,
		Tags:             []string{"alpha", "beta"},
		DueDate:          strPtr("2026-01-01"),
		EstimatedMinutes: 45,
		PriorityScore:    intPtr(4),
		UrgencyScore:     intPtr(7),
		EnergyRequired:   intPtr(2),
		ContextTag:       strPtr("编码"),
		BlockedBy:        []int64{blocker},
		RecurrenceRule:   "FREQ=DAILY",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	done := domain.TaskStatusDone
	// 先完成 blocker：被阻塞任务未 force 时不能完成（Task 11 阻塞语义）。
	if _, err := ops.Update(blocker, UpdatePatch{Status: &done}, getRow(t, ops, blocker).Version); err != nil {
		t.Fatalf("complete blocker: %v", err)
	}
	res, err := ops.Update(id, UpdatePatch{Status: &done}, getRow(t, ops, id).Version)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if res.NextTaskID == nil {
		t.Fatal("next_task_id=nil, want non-nil")
	}
	next := getRow(t, ops, *res.NextTaskID)

	if next.ProjectID == nil || *next.ProjectID != projectID {
		t.Errorf("next project_id=%v, want %d", next.ProjectID, projectID)
	}
	if next.Notes != "details" {
		t.Errorf("next notes=%q, want details", next.Notes)
	}
	if next.EstimatedMinutes != 45 {
		t.Errorf("next estimated_minutes=%d, want 45", next.EstimatedMinutes)
	}
	if next.PriorityScore != 4 || next.UrgencyScore != 7 || next.EnergyRequired != 2 {
		t.Errorf("next scores=%d/%d/%d, want 4/7/2", next.PriorityScore, next.UrgencyScore, next.EnergyRequired)
	}
	if next.ContextTag != "编码" {
		t.Errorf("next context_tag=%q, want 编码", next.ContextTag)
	}
	if len(next.BlockedBy) != 1 || next.BlockedBy[0] != blocker {
		t.Errorf("next blocked_by=%v, want [%d]", next.BlockedBy, blocker)
	}
	if next.Source != "manual" {
		t.Errorf("next source=%q, want manual", next.Source)
	}

	tags, err := store.GetTaskTags(next.ID)
	if err != nil {
		t.Fatalf("get next tags: %v", err)
	}
	got := make([]string, 0, len(tags))
	for _, tg := range tags {
		got = append(got, tg.Name)
	}
	if len(got) != 2 || got[0] != "alpha" || got[1] != "beta" {
		t.Errorf("next tags=%v, want [alpha beta]", got)
	}
}

// TestCompleteRecurring_SecondPatchConflicts: 同 version 再次 PATCH done →
// ErrVersionConflict，且仅生成 1 条下一实例。
func TestCompleteRecurring_SecondPatchConflicts(t *testing.T) {
	ops, store := newRecurringOps(t)

	id, err := ops.Create(CreateInput{
		Title:          "conflict",
		DueDate:        strPtr("2026-01-01"),
		RecurrenceRule: "FREQ=DAILY",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	old := getRow(t, ops, id)

	done := domain.TaskStatusDone
	res, err := ops.Update(id, UpdatePatch{Status: &done}, old.Version)
	if err != nil {
		t.Fatalf("first complete: %v", err)
	}
	if res.NextTaskID == nil {
		t.Fatal("first complete: next_task_id=nil, want non-nil")
	}

	if _, err := ops.Update(id, UpdatePatch{Status: &done}, old.Version); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("second complete err=%v, want ErrVersionConflict", err)
	}

	cnt, err := store.CountSeries(id)
	if err != nil {
		t.Fatalf("count series: %v", err)
	}
	if cnt != 2 {
		t.Errorf("series count=%d, want 2 (original + exactly one next)", cnt)
	}
}

// TestRecurrence_OnSubtaskRejected: 子任务带重复规则 → recurrence_on_subtask。
func TestRecurrence_OnSubtaskRejected(t *testing.T) {
	ops := New(newStore(t))
	parentID := mustCreate(t, ops, "parent")

	_, err := ops.Create(CreateInput{
		Title:          "child",
		ParentID:       &parentID,
		RecurrenceRule: "FREQ=DAILY",
	})
	if !errors.Is(err, ErrRecurrenceOnSubtask) {
		t.Fatalf("err=%v, want ErrRecurrenceOnSubtask", err)
	}
	var de *Error
	if !errors.As(err, &de) || de.Code != "recurrence_on_subtask" {
		t.Fatalf("err=%v, want code recurrence_on_subtask", err)
	}

	// 子任务不带重复规则仍可创建。
	if _, err := ops.Create(CreateInput{Title: "plain child", ParentID: &parentID}); err != nil {
		t.Fatalf("plain subtask should be allowed: %v", err)
	}
}

// TestCreateRecurring_SetsSeriesID: 顶层带有效规则时 series_id = 自身 id；
// 无规则任务 series_id 为 nil。
func TestCreateRecurring_SetsSeriesID(t *testing.T) {
	ops := New(newStore(t))

	id, err := ops.Create(CreateInput{
		Title:          "weekly",
		RecurrenceRule: "FREQ=WEEKLY;BYDAY=MO",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	row := getRow(t, ops, id)
	if row.RecurrenceSeriesID == nil || *row.RecurrenceSeriesID != id {
		t.Fatalf("series_id=%v, want %d", row.RecurrenceSeriesID, id)
	}

	plain := mustCreate(t, ops, "plain")
	if got := getRow(t, ops, plain).RecurrenceSeriesID; got != nil {
		t.Errorf("plain series_id=%v, want nil", got)
	}
}

// TestRecurrenceRuleTrimmed: 创建与更新都存储去掉首尾空白的规则；
// 纯空白规则按无规则处理。
func TestRecurrenceRuleTrimmed(t *testing.T) {
	ops := New(newStore(t))

	id, err := ops.Create(CreateInput{
		Title:          "trimmed",
		RecurrenceRule: "  FREQ=DAILY  ",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := getRow(t, ops, id).RecurrenceRule; got != "FREQ=DAILY" {
		t.Errorf("create stored rule=%q, want %q", got, "FREQ=DAILY")
	}

	blank, err := ops.Create(CreateInput{
		Title:          "blank",
		RecurrenceRule: "   ",
	})
	if err != nil {
		t.Fatalf("create blank: %v", err)
	}
	blankRow := getRow(t, ops, blank)
	if blankRow.RecurrenceRule != "" || blankRow.RecurrenceSeriesID != nil {
		t.Errorf("whitespace rule persisted: rule=%q series=%v, want empty/nil",
			blankRow.RecurrenceRule, blankRow.RecurrenceSeriesID)
	}

	updated, err := ops.Update(blank, UpdatePatch{
		RecurrenceRule: strPtr("  FREQ=WEEKLY  "),
	}, blankRow.Version)
	if err != nil {
		t.Fatalf("update rule: %v", err)
	}
	if updated.Task.RecurrenceRule != "FREQ=WEEKLY" {
		t.Errorf("update stored rule=%q, want %q", updated.Task.RecurrenceRule, "FREQ=WEEKLY")
	}
}

// TestCreateRecurring_InvalidRuleRejected: 非法规则 → invalid_recurrence。
func TestCreateRecurring_InvalidRuleRejected(t *testing.T) {
	ops := New(newStore(t))

	_, err := ops.Create(CreateInput{Title: "bad", RecurrenceRule: "FREQ=HOURLY"})
	var de *Error
	if !errors.As(err, &de) || de.Code != "invalid_recurrence" {
		t.Fatalf("err=%v, want invalid_recurrence", err)
	}
}

// TestUpdateRecurrence_OnSubtaskRejected: PATCH 给子任务设置重复规则（或把带规则的
// 任务设为子任务）→ recurrence_on_subtask，且不落任何字段/不 bump version。
func TestUpdateRecurrence_OnSubtaskRejected(t *testing.T) {
	ops := New(newStore(t))
	parentID := mustCreate(t, ops, "parent")

	subID, err := ops.Create(CreateInput{Title: "child", ParentID: &parentID})
	if err != nil {
		t.Fatalf("create subtask: %v", err)
	}
	before := getRow(t, ops, subID)

	_, err = ops.Update(subID, UpdatePatch{RecurrenceRule: strPtr("FREQ=DAILY")}, before.Version)
	if !errors.Is(err, ErrRecurrenceOnSubtask) {
		t.Fatalf("patch subtask rule err=%v, want ErrRecurrenceOnSubtask", err)
	}
	var de *Error
	if !errors.As(err, &de) || de.Code != "recurrence_on_subtask" {
		t.Fatalf("err=%v, want code recurrence_on_subtask", err)
	}
	after := getRow(t, ops, subID)
	if after.RecurrenceRule != "" || after.RecurrenceSeriesID != nil || after.Version != before.Version {
		t.Errorf("rejected patch persisted: rule=%q series=%v version=%d (want empty/nil/%d)",
			after.RecurrenceRule, after.RecurrenceSeriesID, after.Version, before.Version)
	}

	// 同一次 PATCH 同时设置 parent_id + 规则 → 同样被拒且不落库。
	plain := mustCreate(t, ops, "plain")
	plainBefore := getRow(t, ops, plain)
	_, err = ops.Update(plain, UpdatePatch{
		ParentID:       &parentID,
		RecurrenceRule: strPtr("FREQ=DAILY"),
	}, plainBefore.Version)
	if !errors.Is(err, ErrRecurrenceOnSubtask) {
		t.Fatalf("patch parent+rule err=%v, want ErrRecurrenceOnSubtask", err)
	}
	plainAfter := getRow(t, ops, plain)
	if plainAfter.ParentID != nil || plainAfter.RecurrenceRule != "" || plainAfter.Version != plainBefore.Version {
		t.Errorf("rejected patch persisted: parent=%v rule=%q version=%d",
			plainAfter.ParentID, plainAfter.RecurrenceRule, plainAfter.Version)
	}

	// 已带规则的顶层任务被改为子任务 → 同样拒绝。
	recID, err := ops.Create(CreateInput{Title: "rec", RecurrenceRule: "FREQ=DAILY"})
	if err != nil {
		t.Fatalf("create recurring: %v", err)
	}
	recBefore := getRow(t, ops, recID)
	_, err = ops.Update(recID, UpdatePatch{ParentID: &parentID}, recBefore.Version)
	if !errors.Is(err, ErrRecurrenceOnSubtask) {
		t.Fatalf("adopt recurring task err=%v, want ErrRecurrenceOnSubtask", err)
	}
	recAfter := getRow(t, ops, recID)
	if recAfter.ParentID != nil || recAfter.Version != recBefore.Version {
		t.Errorf("rejected adopt persisted: parent=%v version=%d", recAfter.ParentID, recAfter.Version)
	}
}

// TestUpdateRecurring_BackfillsSeriesID: 非重复顶层任务 PATCH 加规则后回填
// recurrence_series_id = id；COUNT=2 时共生成 2 个实例；移除规则不清空 series_id。
func TestUpdateRecurring_BackfillsSeriesID(t *testing.T) {
	ops, store := newRecurringOps(t)

	id, err := ops.Create(CreateInput{
		Title:   "plain",
		DueDate: strPtr("2026-01-01"),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	before := getRow(t, ops, id)
	if before.RecurrenceSeriesID != nil {
		t.Fatalf("new non-recurring series_id=%v, want nil", before.RecurrenceSeriesID)
	}

	res, err := ops.Update(id, UpdatePatch{
		RecurrenceRule: strPtr("FREQ=DAILY;COUNT=2"),
	}, before.Version)
	if err != nil {
		t.Fatalf("patch rule: %v", err)
	}
	if res.Task.RecurrenceSeriesID == nil || *res.Task.RecurrenceSeriesID != id {
		t.Fatalf("series_id=%v, want %d", res.Task.RecurrenceSeriesID, id)
	}
	if res.Task.Version != before.Version+1 {
		t.Errorf("version=%d, want %d (single normal bump)", res.Task.Version, before.Version+1)
	}

	done := domain.TaskStatusDone
	res1, err := ops.Update(id, UpdatePatch{Status: &done}, res.Task.Version)
	if err != nil {
		t.Fatalf("first complete: %v", err)
	}
	if res1.NextTaskID == nil {
		t.Fatal("first complete: next_task_id=nil, want non-nil")
	}
	next := getRow(t, ops, *res1.NextTaskID)
	if next.RecurrenceSeriesID == nil || *next.RecurrenceSeriesID != id {
		t.Errorf("next series_id=%v, want %d", next.RecurrenceSeriesID, id)
	}

	res2, err := ops.Update(next.ID, UpdatePatch{Status: &done}, next.Version)
	if err != nil {
		t.Fatalf("second complete: %v", err)
	}
	if res2.NextTaskID != nil {
		t.Errorf("second complete: next_task_id=%d, want nil (COUNT=2 reached)", *res2.NextTaskID)
	}
	cnt, err := store.CountSeries(id)
	if err != nil {
		t.Fatalf("count series: %v", err)
	}
	if cnt != 2 {
		t.Errorf("series count=%d, want 2", cnt)
	}

	// 移除规则不清空 series_id。
	keepID, err := ops.Create(CreateInput{
		Title:          "keep series",
		RecurrenceRule: "FREQ=DAILY",
	})
	if err != nil {
		t.Fatalf("create keep: %v", err)
	}
	cleared, err := ops.Update(keepID, UpdatePatch{ClearRecurrenceRule: true}, getRow(t, ops, keepID).Version)
	if err != nil {
		t.Fatalf("clear rule: %v", err)
	}
	if cleared.Task.RecurrenceSeriesID == nil || *cleared.Task.RecurrenceSeriesID != keepID {
		t.Errorf("series_id after clear=%v, want %d (must not be cleared)", cleared.Task.RecurrenceSeriesID, keepID)
	}
}
