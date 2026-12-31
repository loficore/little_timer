package tasks

import (
	"errors"
	"reflect"
	"testing"

	"little-timer/internal/domain"
)

// TestBlockedBy_UnknownIdRejected: blocked_by 引用不存在的任务 → blocked_by_cycle（400）。
func TestBlockedBy_UnknownIdRejected(t *testing.T) {
	ops := New(newStore(t))
	id := mustCreate(t, ops, "t")

	bad := []int64{9999}
	_, err := ops.Update(id, UpdatePatch{BlockedBy: &bad}, getRow(t, ops, id).Version)
	if !errors.Is(err, ErrBlockedByCycle) {
		t.Fatalf("update err=%v, want ErrBlockedByCycle", err)
	}
	var de *Error
	if !errors.As(err, &de) || de.Code != "blocked_by_cycle" {
		t.Fatalf("err=%v, want code blocked_by_cycle", err)
	}
	if row := getRow(t, ops, id); len(row.BlockedBy) != 0 {
		t.Fatalf("blocked_by should stay empty, got %v", row.BlockedBy)
	}

	// Create 同样拒绝未知 id，且不创建任务。
	if _, cerr := ops.Create(CreateInput{Title: "bad", BlockedBy: []int64{9999}}); !errors.Is(cerr, ErrBlockedByCycle) {
		t.Fatalf("create err=%v, want ErrBlockedByCycle", cerr)
	}
}

// TestBlockedBy_SelfRejected: blocked_by 含自身 → blocked_by_cycle。
func TestBlockedBy_SelfRejected(t *testing.T) {
	ops := New(newStore(t))
	id := mustCreate(t, ops, "t")

	self := []int64{id}
	_, err := ops.Update(id, UpdatePatch{BlockedBy: &self}, getRow(t, ops, id).Version)
	if !errors.Is(err, ErrBlockedByCycle) {
		t.Fatalf("err=%v, want ErrBlockedByCycle", err)
	}
	if row := getRow(t, ops, id); len(row.BlockedBy) != 0 {
		t.Fatalf("blocked_by should stay empty, got %v", row.BlockedBy)
	}
}

// TestBlockedBy_CycleRejected: A 依赖 B，再让 B 依赖 A 形成环 → blocked_by_cycle。
func TestBlockedBy_CycleRejected(t *testing.T) {
	ops := New(newStore(t))
	a := mustCreate(t, ops, "A")
	b := mustCreate(t, ops, "B")

	// A blocked_by B（A → B）。
	blockedByB := []int64{b}
	if _, err := ops.Update(a, UpdatePatch{BlockedBy: &blockedByB}, getRow(t, ops, a).Version); err != nil {
		t.Fatalf("A blocked_by B: %v", err)
	}

	// B blocked_by A 会形成 A → B → A 的环。
	blockedByA := []int64{a}
	_, err := ops.Update(b, UpdatePatch{BlockedBy: &blockedByA}, getRow(t, ops, b).Version)
	if !errors.Is(err, ErrBlockedByCycle) {
		t.Fatalf("cycle err=%v, want ErrBlockedByCycle", err)
	}
	var de *Error
	if !errors.As(err, &de) || de.Code != "blocked_by_cycle" {
		t.Fatalf("err=%v, want code blocked_by_cycle", err)
	}
	if row := getRow(t, ops, b); len(row.BlockedBy) != 0 {
		t.Fatalf("blocked_by should stay empty, got %v", row.BlockedBy)
	}
}

// TestCompleteBlockedTask_ReturnsBlockedBy: 存在未完成 blocker 时完成被拒，
// 返回 ErrTaskBlocked 且带 blocked_by 列表；任务保持 active 不落库。
func TestCompleteBlockedTask_ReturnsBlockedBy(t *testing.T) {
	ops := New(newStore(t))
	blocker := mustCreate(t, ops, "blocker")
	task, err := ops.Create(CreateInput{Title: "blocked", BlockedBy: []int64{blocker}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	done := domain.TaskStatusDone
	_, err = ops.Update(task, UpdatePatch{Status: &done}, getRow(t, ops, task).Version)
	if !errors.Is(err, ErrTaskBlocked) {
		t.Fatalf("err=%v, want ErrTaskBlocked", err)
	}
	var be *TaskBlockedError
	if !errors.As(err, &be) {
		t.Fatalf("err=%v, want *TaskBlockedError", err)
	}
	if !reflect.DeepEqual(be.BlockedBy, []int64{blocker}) {
		t.Fatalf("blocked_by=%v, want [%d]", be.BlockedBy, blocker)
	}
	if row := getRow(t, ops, task); row.Status == domain.TaskStatusDone || row.CompletedAt != nil {
		t.Fatalf("blocked task must not complete: status=%q completed_at=%v", row.Status, row.CompletedAt)
	}
}

// TestCompleteBlockedTask_Force: force=true 跳过阻塞检查直接完成。
func TestCompleteBlockedTask_Force(t *testing.T) {
	ops := New(newStore(t))
	blocker := mustCreate(t, ops, "blocker")
	task, err := ops.Create(CreateInput{Title: "blocked", BlockedBy: []int64{blocker}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	done := domain.TaskStatusDone
	force := true
	res, err := ops.Update(task, UpdatePatch{Status: &done, Force: &force}, getRow(t, ops, task).Version)
	if err != nil {
		t.Fatalf("force complete: %v", err)
	}
	if res.Task.Status != domain.TaskStatusDone {
		t.Errorf("status=%q, want done", res.Task.Status)
	}
	if res.Task.CompletedAt == nil {
		t.Error("completed_at=nil, want non-nil")
	}
}

// TestCompleteAfterBlockerDone: blocker 完成后，被阻塞任务可正常完成。
func TestCompleteAfterBlockerDone(t *testing.T) {
	ops := New(newStore(t))
	blocker := mustCreate(t, ops, "blocker")
	task, err := ops.Create(CreateInput{Title: "blocked", BlockedBy: []int64{blocker}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	done := domain.TaskStatusDone
	if _, err := ops.Update(blocker, UpdatePatch{Status: &done}, getRow(t, ops, blocker).Version); err != nil {
		t.Fatalf("complete blocker: %v", err)
	}
	res, err := ops.Update(task, UpdatePatch{Status: &done}, getRow(t, ops, task).Version)
	if err != nil {
		t.Fatalf("complete after blocker done: %v", err)
	}
	if res.Task.Status != domain.TaskStatusDone {
		t.Errorf("status=%q, want done", res.Task.Status)
	}
}

// TestCompleteBlockedRecurring_ReturnsBlockedBy: 重复任务完成路径同样先过
// 阻塞检查，被阻塞时不得写入状态，也不得生成下一实例。
func TestCompleteBlockedRecurring_ReturnsBlockedBy(t *testing.T) {
	ops, store := newRecurringOps(t)
	blocker := mustCreate(t, ops, "blocker")
	task, err := ops.Create(CreateInput{
		Title:          "recurring blocked",
		BlockedBy:      []int64{blocker},
		RecurrenceRule: "FREQ=DAILY",
		DueDate:        strPtr("2026-01-01"),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	done := domain.TaskStatusDone
	_, err = ops.Update(task, UpdatePatch{Status: &done}, getRow(t, ops, task).Version)
	if !errors.Is(err, ErrTaskBlocked) {
		t.Fatalf("err=%v, want ErrTaskBlocked", err)
	}
	var be *TaskBlockedError
	if !errors.As(err, &be) || !reflect.DeepEqual(be.BlockedBy, []int64{blocker}) {
		t.Fatalf("err=%v, want TaskBlockedError blocked_by=[%d]", err, blocker)
	}
	if row := getRow(t, ops, task); row.Status == domain.TaskStatusDone {
		t.Fatalf("recurring task must stay not-done, got %q", row.Status)
	}
	rows, lerr := store.ListTasks("", nil, 100, 0)
	if lerr != nil {
		t.Fatalf("list: %v", lerr)
	}
	if len(rows) != 2 { // blocker + 原任务，未生成下一实例
		t.Fatalf("task count=%d, want 2 (no next instance)", len(rows))
	}
}
