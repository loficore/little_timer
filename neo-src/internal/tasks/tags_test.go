package tasks

import (
	"errors"
	"testing"

	"little-timer/internal/domain"
)

// TestTagCreateDelete：创建→列表→空名/乐观锁校验→删除。
func TestTagCreateDelete(t *testing.T) {
	store := newStore(t)
	ops := New(store)

	id, err := ops.CreateTag("工作", "#112233")
	if err != nil {
		t.Fatalf("create tag: %v", err)
	}

	list, err := ops.ListTags()
	if err != nil {
		t.Fatalf("list tags: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("len(list)=%d, want 1", len(list))
	}
	tag := list[0]
	if tag.ID != id || tag.Name != "工作" || tag.Color != "#112233" || tag.Version != 0 {
		t.Errorf("tag=%+v, want id=%d name=工作 color=#112233 version=0", tag, id)
	}

	// 默认颜色：不传 color 时落 #64748b。
	id2, err := ops.CreateTag("默认", "")
	if err != nil {
		t.Fatalf("create default color: %v", err)
	}
	tag2, err := ops.GetTag(id2)
	if err != nil {
		t.Fatalf("get tag: %v", err)
	}
	if tag2.Color != "#64748b" {
		t.Errorf("default color=%q, want #64748b", tag2.Color)
	}

	// 空名 / 纯空白 → ErrTagNameRequired（invalid_tag）。
	for _, name := range []string{"", "   "} {
		if _, err := ops.CreateTag(name, ""); !errors.Is(err, ErrTagNameRequired) {
			t.Fatalf("create name=%q err=%v, want ErrTagNameRequired", name, err)
		}
	}
	var de *Error
	if _, err := ops.CreateTag("", ""); !errors.As(err, &de) || de.Code != "invalid_tag" {
		t.Fatalf("err=%v, want code invalid_tag", err)
	}

	// 过期 version 删除 → ErrVersionConflict。
	if err := ops.DeleteTag(id, 5); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale delete err=%v, want ErrVersionConflict", err)
	}

	// 删除成功（version 0）后列表只剩另一个标签。
	if err := ops.DeleteTag(id, 0); err != nil {
		t.Fatalf("delete: %v", err)
	}
	list, err = ops.ListTags()
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(list) != 1 || list[0].ID != id2 {
		t.Fatalf("list after delete=%+v, want only id=%d", list, id2)
	}

	if err := ops.DeleteTag(id2, 0); err != nil {
		t.Fatalf("delete second: %v", err)
	}
	list, err = ops.ListTags()
	if err != nil {
		t.Fatalf("list after second delete: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("list=%+v, want empty", list)
	}
}

// TestTagNameCaseInsensitiveUnique：大小写不敏感唯一（"work"/"Work" 冲突），
// EnsureTagNames 复用已有标签而非重复创建。
func TestTagNameCaseInsensitiveUnique(t *testing.T) {
	store := newStore(t)
	ops := New(store)

	id, err := ops.CreateTag("work", "#111111")
	if err != nil {
		t.Fatalf("create first: %v", err)
	}

	if _, err := ops.CreateTag("Work", "#000000"); !errors.Is(err, ErrTagNameTaken) {
		t.Fatalf("duplicate create err=%v, want ErrTagNameTaken", err)
	}
	var de *Error
	if _, err := ops.CreateTag("WORK", ""); !errors.As(err, &de) || de.Code != "tag_name_taken" {
		t.Fatalf("err=%v, want code tag_name_taken", err)
	}

	list, err := ops.ListTags()
	if err != nil {
		t.Fatalf("list tags: %v", err)
	}
	if len(list) != 1 || list[0].Name != "work" || list[0].Color != "#111111" {
		t.Fatalf("list=%+v, want single work/#111111", list)
	}

	// EnsureTagNames：大小写不敏感命中已有标签，缺失的按默认色创建。
	ids, err := store.EnsureTagNames([]string{"WORK", "home"})
	if err != nil {
		t.Fatalf("ensure tags: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("len(ids)=%d, want 2", len(ids))
	}
	if ids[0] != id {
		t.Errorf("ids[0]=%d, want existing id=%d", ids[0], id)
	}
	home, err := store.GetTag(ids[1])
	if err != nil {
		t.Fatalf("get home tag: %v", err)
	}
	if home.Name != "home" || home.Color != "#64748b" {
		t.Errorf("home=%+v, want name=home color=#64748b", home)
	}

	list, err = ops.ListTags()
	if err != nil {
		t.Fatalf("list tags after ensure: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("len(list)=%d, want 2 (no duplicate case variant)", len(list))
	}
}

// TestSetTaskTagsReplacesAndEnsures：全量替换、空列表清空、大小写去重、
// 批量查询以及删除标签级联清理 task_tags。
func TestSetTaskTagsReplacesAndEnsures(t *testing.T) {
	store := newStore(t)

	taskID, err := store.CreateTask("任务一", "manual")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	task2, err := store.CreateTask("任务二", "manual")
	if err != nil {
		t.Fatalf("create task2: %v", err)
	}

	// ["work","Work","home"]：大小写去重后只有两个标签，缺失的按默认色创建。
	if err := store.SetTaskTags(taskID, []string{"work", "Work", "home"}); err != nil {
		t.Fatalf("set task tags: %v", err)
	}
	tags, err := store.GetTaskTags(taskID)
	if err != nil {
		t.Fatalf("get task tags: %v", err)
	}
	if len(tags) != 2 {
		t.Fatalf("len(tags)=%d, want 2 (dedupe case variant): %+v", len(tags), tags)
	}
	names := map[string]domain.Tag{}
	for _, tg := range tags {
		names[tg.Name] = tg
		if tg.Color != "#64748b" {
			t.Errorf("tag %q color=%q, want default #64748b", tg.Name, tg.Color)
		}
	}
	if _, ok := names["work"]; !ok {
		t.Errorf("missing work tag: %+v", tags)
	}
	if _, ok := names["home"]; !ok {
		t.Errorf("missing home tag: %+v", tags)
	}

	// 全量替换：只保留 home。
	if err := store.SetTaskTags(taskID, []string{"home"}); err != nil {
		t.Fatalf("replace task tags: %v", err)
	}
	tags, err = store.GetTaskTags(taskID)
	if err != nil {
		t.Fatalf("get task tags after replace: %v", err)
	}
	if len(tags) != 1 || tags[0].Name != "home" {
		t.Fatalf("tags after replace=%+v, want only home", tags)
	}

	// 给第二个任务挂 work，验证批量查询按任务分组。
	if err := store.SetTaskTags(task2, []string{"work"}); err != nil {
		t.Fatalf("set task2 tags: %v", err)
	}
	batch, err := store.ListTaskTagsBatch([]int64{taskID, task2})
	if err != nil {
		t.Fatalf("list task tags batch: %v", err)
	}
	if len(batch[taskID]) != 1 || batch[taskID][0].Name != "home" {
		t.Fatalf("batch[taskID]=%+v, want [home]", batch[taskID])
	}
	if len(batch[task2]) != 1 || batch[task2][0].Name != "work" {
		t.Fatalf("batch[task2]=%+v, want [work]", batch[task2])
	}

	// 删除标签级联清 task_tags。
	workTag := batch[task2][0]
	if err := store.DeleteTag(workTag.ID, workTag.Version); err != nil {
		t.Fatalf("delete tag: %v", err)
	}
	after, err := store.GetTaskTags(task2)
	if err != nil {
		t.Fatalf("get task tags after tag delete: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("task2 tags after tag delete=%+v, want empty", after)
	}

	// 空列表清空。
	if err := store.SetTaskTags(taskID, []string{}); err != nil {
		t.Fatalf("clear task tags: %v", err)
	}
	tags, err = store.GetTaskTags(taskID)
	if err != nil {
		t.Fatalf("get task tags after clear: %v", err)
	}
	if len(tags) != 0 {
		t.Fatalf("tags after clear=%+v, want empty", tags)
	}

	// 空输入批量查询返回空 map。
	empty, err := store.ListTaskTagsBatch(nil)
	if err != nil {
		t.Fatalf("list task tags batch empty: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("empty batch=%+v, want empty map", empty)
	}
}
