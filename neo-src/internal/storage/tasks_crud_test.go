package storage

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"little-timer/internal/domain"
)

func TestCreateAndGetTask_WithSubtasks(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	id, err := c.CreateTask("准备下周汇报 PPT", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if id == 0 {
		t.Fatal("task id should be non-zero")
	}

	subID, err := c.CreateSubtask(id, "收集业务数据", 20, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if subID == 0 {
		t.Fatal("subtask id should be non-zero")
	}

	task, subs, err := c.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	if task.Title != "准备下周汇报 PPT" {
		t.Errorf("title mismatch: %q", task.Title)
	}
	if task.Status != domain.TaskStatusInbox {
		t.Errorf("default status should be inbox, got %q", task.Status)
	}
	if len(subs) != 1 || subs[0].Title != "收集业务数据" {
		t.Errorf("subtasks mismatch: %+v", subs)
	}
	if subs[0].EstimatedMinutes != 20 {
		t.Errorf("subtask estimated_minutes = %d", subs[0].EstimatedMinutes)
	}
}

func TestUpdateTask_PointerSemantics(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	id, _ := c.CreateTask("原文本", "manual")
	if err := c.UpdateTask(id, TaskUpdateFields{
		Title:   stringPtr("新标题"),
		Notes:   stringPtr("备注"),
		DueDate: stringPtr("2026-12-01"),
		Pinned:  boolPtr(true),
	}, 0); err != nil {
		t.Fatalf("update: %v", err)
	}

	task, _, _ := c.GetTask(id)
	if task.Title != "新标题" {
		t.Errorf("title = %q", task.Title)
	}
	if task.Notes != "备注" {
		t.Errorf("notes = %q", task.Notes)
	}
	if task.DueDate == nil || *task.DueDate != "2026-12-01" {
		t.Errorf("due_date = %v", task.DueDate)
	}
	if !task.Pinned {
		t.Errorf("pinned should be true")
	}

	// 局部更新:只改 Title → 其他字段不变。(version 已由上一次 update 增到 1)
	if err := c.UpdateTask(id, TaskUpdateFields{
		Title: stringPtr("再次更新"),
	}, 1); err != nil {
		t.Fatal(err)
	}
	task, _, _ = c.GetTask(id)
	if task.Title != "再次更新" {
		t.Errorf("title after partial = %q", task.Title)
	}
	if task.Notes != "备注" {
		t.Errorf("notes changed unexpectedly: %q", task.Notes)
	}

	// ClearDueDate:true → due_date 变 NULL。(此时 version=2)
	if err := c.UpdateTask(id, TaskUpdateFields{ClearDueDate: true}, 2); err != nil {
		t.Fatal(err)
	}
	task, _, _ = c.GetTask(id)
	if task.DueDate != nil {
		t.Errorf("due_date not cleared: %v", task.DueDate)
	}
}

func TestAppendSubtasks_OnlyAddsNoDelete(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	taskID, _ := c.CreateTask("t", "manual")
	old1, _ := c.CreateSubtask(taskID, "旧1", 10, nil, 0)
	old2, _ := c.CreateSubtask(taskID, "旧2", 20, nil, 1)
	done := domain.SubtaskStatusDone
	if err := c.UpdateSubtask(old1, SubtaskUpdateFields{Status: &done}, 0); err != nil {
		t.Fatal(err)
	}

	// append 纯追加,不做 title 去重(spec §3.3 / Q2):"旧2" 重名也插入
	err := c.AppendSubtasks(taskID, []SubtaskInput{
		{Title: "新增1", EstimatedMinutes: 30},
		{Title: "旧2", EstimatedMinutes: 99},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, subs, err := c.GetTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, s := range subs {
		titles = append(titles, s.Title)
	}
	if len(subs) != 4 {
		t.Fatalf("append 后子任务数 = %d, want 4: %v", len(subs), titles)
	}
	// 旧1(带 done)仍在,状态未被改
	for _, s := range subs {
		if s.ID == old1 && s.Status != domain.SubtaskStatusDone {
			t.Error("append 修改了已 done 子任务的状态")
		}
	}
	_ = old2
}

func TestReplaceSubtasksKeepDone(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	taskID, _ := c.CreateTask("t", "manual")
	keep, _ := c.CreateSubtask(taskID, "已完成", 10, nil, 0)
	drop, _ := c.CreateSubtask(taskID, "未完成", 20, nil, 1)
	done := domain.SubtaskStatusDone
	active := domain.SubtaskStatusActive
	if err := c.UpdateSubtask(keep, SubtaskUpdateFields{Status: &done}, 0); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateSubtask(drop, SubtaskUpdateFields{Status: &active}, 0); err != nil {
		t.Fatal(err)
	}

	err := c.ReplaceSubtasksKeepDone(taskID, []SubtaskInput{{Title: "新的", EstimatedMinutes: 30}})
	if err != nil {
		t.Fatal(err)
	}

	_, subs, err := c.GetTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, s := range subs {
		titles = append(titles, s.Title)
	}
	if !containsStr(titles, "已完成") {
		t.Error("replace 删了 done 子任务")
	}
	if containsStr(titles, "未完成") {
		t.Error("replace 未删除非 done 子任务")
	}
	if !containsStr(titles, "新的") {
		t.Error("replace 未插入新子任务")
	}
}

func containsStr(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func stringPtr(s string) *string { return &s }
func boolPtr(b bool) *bool       { return &b }
func intPtr(i int) *int          { return &i }

// TestUpdateTask_VersionConflict_ReturnsErrVersionConflict 验证乐观锁:
// 第一次 UpdateTask(version=0) 成功并把 version 自增到 1;
// 用旧 version=0 再次 UpdateTask → 必须返回 ErrVersionConflict,且错误
// 消息携带当前 server 版本(便于 UI 重新拉取后回写)。
func TestUpdateTask_VersionConflict_ReturnsErrVersionConflict(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	taskID, _ := c.CreateTask("t", "manual")
	// 新建 task 的 version=0 -> 第一次 update 用 version=0 应成功。
	title := "new"
	if err := c.UpdateTask(taskID, TaskUpdateFields{Title: &title}, 0); err != nil {
		t.Fatalf("first update with version=0: %v", err)
	}
	// version 现在是 1;再用 version=0 旧版本应被拒。
	err := c.UpdateTask(taskID, TaskUpdateFields{Title: &title}, 0)
	if err == nil {
		t.Fatal("expected ErrVersionConflict, got nil")
	}
	if !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("want errors.Is(err, ErrVersionConflict), got %v", err)
	}
	// 错误应携带 server 端当前 version(=1)用于客户端刷新。
	var ver int64
	_, scanErr := fmt.Sscanf(err.Error(), "task version conflict (current=%d)", &ver)
	if scanErr != nil || ver != 1 {
		t.Errorf("ErrVersionConflict 应携带 current=%d, got %q", 1, err.Error())
	}
}

// TestUpdateTask_GetTaskVersion 验证 GetTaskVersion 返回当前 server 版本,
// 后续 UpdateTask 用这个版本应能成功。
func TestUpdateTask_GetTaskVersion(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	taskID, _ := c.CreateTask("t", "manual")
	v, err := c.GetTaskVersion(taskID)
	if err != nil {
		t.Fatalf("GetTaskVersion: %v", err)
	}
	if v != 0 {
		t.Errorf("fresh task version = %d, want 0", v)
	}
	title := "x"
	if err := c.UpdateTask(taskID, TaskUpdateFields{Title: &title}, v); err != nil {
		t.Fatalf("update with fresh version: %v", err)
	}
	v2, _ := c.GetTaskVersion(taskID)
	if v2 != 1 {
		t.Errorf("after update version = %d, want 1", v2)
	}
}

// TestUpdateTaskTx_VersionConflict_ReturnsErrVersionConflict 验证事务变体:
// 同样走 updateWithVersion 集中函数,语义与非-tx 一致。该测试刻意 rollback
// 事务,只验证乐观锁分支不影响外部状态。
func TestUpdateTaskTx_VersionConflict_ReturnsErrVersionConflict(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	taskID, _ := c.CreateTask("t", "manual")
	// 直接把 version 推到 1,然后用 version=0 在事务中更新应被拒。
	if _, err := m.DB().Exec(`UPDATE tasks SET version=1 WHERE id=?`, taskID); err != nil {
		t.Fatal(err)
	}

	tx, err := m.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	title := "tx"
	err = c.UpdateTaskTx(tx, taskID, TaskUpdateFields{Title: &title}, 0)
	if !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("tx variant want ErrVersionConflict, got %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	// 回滚了 → DB 上 title 未变,version 仍为 1(我们刚推的)。
	var gotTitle string
	var ver int64
	if err := m.DB().QueryRow(`SELECT title, version FROM tasks WHERE id=?`, taskID).
		Scan(&gotTitle, &ver); err != nil {
		t.Fatal(err)
	}
	if gotTitle == "tx" {
		t.Error("tx 回滚后 title 不应被更新")
	}
	if ver != 1 {
		t.Errorf("tx 回滚后 version = %d, want 1", ver)
	}
}

// TestDeleteTask_VersionConflict_ReturnsErrVersionConflict 验证删除的乐观锁:
// 用错误版本 DELETE → ErrVersionConflict(带 current),行仍在;
// 用正确版本 → 删除成功。
func TestDeleteTask_VersionConflict_ReturnsErrVersionConflict(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	taskID, _ := c.CreateTask("t", "manual")
	// 先把 version 推到 1。
	title := "x"
	if err := c.UpdateTask(taskID, TaskUpdateFields{Title: &title}, 0); err != nil {
		t.Fatalf("seed update: %v", err)
	}

	// 旧 version=0 删除 → 冲突,行仍在。
	err := c.DeleteTask(taskID, 0)
	if !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale delete want ErrVersionConflict, got %v", err)
	}
	if _, _, gerr := c.GetTask(taskID); gerr != nil {
		t.Fatalf("conflict 后 task 应仍存在: %v", gerr)
	}
	// 错误消息应带 current=1(供客户端刷新)。
	var ver int64
	if _, scanErr := fmt.Sscanf(err.Error(), "task version conflict (current=%d)", &ver); scanErr != nil || ver != 1 {
		t.Errorf("ErrVersionConflict 应携带 current=1, got %q", err.Error())
	}

	// 正确 version=1 → 删除成功。
	if err := c.DeleteTask(taskID, 1); err != nil {
		t.Fatalf("correct-version delete: %v", err)
	}
	if _, _, gerr := c.GetTask(taskID); gerr == nil {
		t.Error("删除后 task 不应仍可读出")
	}
}

// TestUpdateSubtask_VersionConflict_ReturnsErrVersionConflict 验证子任务乐观锁:
// 第一次 UpdateSubtask(version=0) 成功并把子任务 version 自增到 1;
// 用旧 version=0 再次更新 → ErrVersionConflict 且带 current=1。
func TestUpdateSubtask_VersionConflict_ReturnsErrVersionConflict(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	taskID, _ := c.CreateTask("t", "manual")
	subID, _ := c.CreateSubtask(taskID, "子任务", 10, nil, 0)

	done := domain.SubtaskStatusDone
	if err := c.UpdateSubtask(subID, SubtaskUpdateFields{Status: &done}, 0); err != nil {
		t.Fatalf("first subtask update with version=0: %v", err)
	}
	// 子任务 version 现在是 1;再用旧 version=0 应被拒。
	active := domain.SubtaskStatusActive
	err := c.UpdateSubtask(subID, SubtaskUpdateFields{Status: &active}, 0)
	if !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale subtask update want ErrVersionConflict, got %v", err)
	}
	var ver int64
	if _, scanErr := fmt.Sscanf(err.Error(), "task version conflict (current=%d)", &ver); scanErr != nil || ver != 1 {
		t.Errorf("ErrVersionConflict 应携带 current=1, got %q", err.Error())
	}
	// 状态未被旧版本覆盖。
	_, subs, _ := c.GetTask(taskID)
	if len(subs) != 1 || subs[0].Status != domain.SubtaskStatusDone {
		t.Errorf("冲突更新不应改状态, got %+v", subs)
	}
	// GetTask 必须把子任务自己的 version 读出来（前端拿它做乐观锁）。
	if len(subs) == 1 && subs[0].Version != 1 {
		t.Errorf("子任务 version 应随更新自增到 1, got %d", subs[0].Version)
	}
}

// TestUpdateSubtask_RejectsNonSubtaskRow 验证 `parent_id IS NOT NULL` 守卫
// 在带 version 的新 SQL 下仍然生效:对顶层 task 调 UpdateSubtask(正确版本)
// 应因 parent_id 为空而不命中,返回 ErrVersionConflict。
func TestUpdateSubtask_RejectsNonSubtaskRow(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	taskID, _ := c.CreateTask("顶层", "manual")
	title := "改名"
	err := c.UpdateSubtask(taskID, SubtaskUpdateFields{Title: &title}, 0)
	if !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("对顶层 task 调 UpdateSubtask 应因 parent_id IS NULL 被拒, got %v", err)
	}
	// 顶层 task 的 title 不应被改。
	task, _, _ := c.GetTask(taskID)
	if task.Title == "改名" {
		t.Error("parent_id IS NOT NULL 守卫失效:顶层 title 被改")
	}
}

func TestListSubtasksBatch(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	taskA, err := c.CreateTask("A", "manual")
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := c.CreateTask("B", "manual")
	if err != nil {
		t.Fatal(err)
	}
	taskC, err := c.CreateTask("C", "manual")
	if err != nil {
		t.Fatal(err)
	}
	noSubs, err := c.CreateTask("无子任务", "manual")
	if err != nil {
		t.Fatal(err)
	}

	// order_index 故意与插入顺序相反,验证组内按 order_index 排序。
	if _, err := c.CreateSubtask(taskA, "A-1", 10, nil, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateSubtask(taskA, "A-0", 10, nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateSubtask(taskB, "B-5", 10, nil, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateSubtask(taskB, "B-3", 10, nil, 3); err != nil {
		t.Fatal(err)
	}
	// taskC 两条 order_index 相同 → 按 id 升序(与 ListSubtasks 一致)。
	if _, err := c.CreateSubtask(taskC, "C-1", 10, nil, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateSubtask(taskC, "C-2", 10, nil, 7); err != nil {
		t.Fatal(err)
	}

	got, err := c.ListSubtasksBatch([]int64{taskA, taskB, taskC, noSubs})
	if err != nil {
		t.Fatalf("ListSubtasksBatch: %v", err)
	}
	want := map[int64][]string{
		taskA: {"A-0", "A-1"},
		taskB: {"B-3", "B-5"},
		taskC: {"C-1", "C-2"},
	}
	if len(got) != len(want) {
		t.Fatalf("map 组数 = %d, want %d: %+v", len(got), len(want), got)
	}
	for id, wantTitles := range want {
		subs, ok := got[id]
		if !ok {
			t.Fatalf("parent %d 不在 map 里", id)
		}
		if len(subs) != len(wantTitles) {
			t.Fatalf("parent %d 子任务数 = %d, want %d", id, len(subs), len(wantTitles))
		}
		for i := range wantTitles {
			if subs[i].Title != wantTitles[i] {
				t.Errorf("parent %d 组内顺序 = %v, want %v", id, titlesOf(subs), wantTitles)
				break
			}
			if subs[i].TaskID != id {
				t.Errorf("parent %d 的子任务 TaskID = %d", id, subs[i].TaskID)
			}
		}
	}
	if _, ok := got[noSubs]; ok {
		t.Error("没有子任务的父任务不应出现在 map 里")
	}

	empty, err := c.ListSubtasksBatch(nil)
	if err != nil {
		t.Fatalf("空入参不应报错: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Errorf("空入参应返回空 map, got %v", empty)
	}
}

// TestListSubtasksBatch_ChunksLargeInput 验证入参超过单条 SQL 的变量上限
// (SQLite 老版本 999)时自动分批,不报 "too many SQL variables"。
func TestListSubtasksBatch_ChunksLargeInput(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "lt.db")
	m := NewSqliteManager().Init(dbPath)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Migrate(); err != nil {
		t.Fatal(err)
	}
	c := m.Tasks()

	taskID, err := c.CreateTask("t", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateSubtask(taskID, "唯一子任务", 10, nil, 0); err != nil {
		t.Fatal(err)
	}

	ids := []int64{taskID}
	for i := 0; i < 1500; i++ {
		ids = append(ids, int64(100000+i)) // 不存在的父任务:只为撑大占位符数量
	}
	got, err := c.ListSubtasksBatch(ids)
	if err != nil {
		t.Fatalf("ListSubtasksBatch(1501 ids): %v", err)
	}
	subs, ok := got[taskID]
	if !ok || len(subs) != 1 || subs[0].Title != "唯一子任务" {
		t.Fatalf("分批后应仍返回真实父任务的子任务, got %+v", got)
	}
}

// titlesOf 抽出子任务标题,便于失败信息阅读。
func titlesOf(subs []domain.SubtaskRow) []string {
	out := make([]string, len(subs))
	for i := range subs {
		out[i] = subs[i].Title
	}
	return out
}
