package tasks

import (
	"errors"
	"testing"
)

// TestProjectCRUD：创建→列表→改名→归档→删除，以及乐观锁冲突。
func TestProjectCRUD(t *testing.T) {
	ops := New(newStore(t))

	id, err := ops.CreateProject(ProjectInput{Name: "工作", Color: "#112233", OrderIndex: 2})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	// 列表（未归档）包含新建项目，默认值正确。
	list, err := ops.ListProjects(false)
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("len(list)=%d, want 1", len(list))
	}
	p := list[0]
	if p.ID != id || p.Name != "工作" || p.Color != "#112233" || p.OrderIndex != 2 {
		t.Errorf("project=%+v, want id=%d name=工作 color=#112233 order=2", p, id)
	}
	if p.Version != 0 {
		t.Errorf("version=%d, want 0", p.Version)
	}
	if p.ArchivedAt != nil {
		t.Errorf("archived_at=%v, want nil", p.ArchivedAt)
	}

	// 默认颜色：不传 color 时落 #6366f1。
	id2, err := ops.CreateProject(ProjectInput{Name: "生活"})
	if err != nil {
		t.Fatalf("create default color: %v", err)
	}
	p2, err := ops.GetProject(id2)
	if err != nil {
		t.Fatalf("get project: %v", err)
	}
	if p2.Color != "#6366f1" {
		t.Errorf("default color=%q, want #6366f1", p2.Color)
	}

	// 改名：version 0 -> 1。
	newName := "工作2"
	p, err = ops.UpdateProject(id, ProjectPatch{Name: &newName}, 0)
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if p.Name != "工作2" {
		t.Errorf("name=%q, want 工作2", p.Name)
	}
	if p.Version != 1 {
		t.Errorf("version=%d, want 1", p.Version)
	}

	// 过期 version 改名 → ErrVersionConflict。
	stale := "旧版本"
	if _, err := ops.UpdateProject(id, ProjectPatch{Name: &stale}, 0); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale update err=%v, want ErrVersionConflict", err)
	}

	// 归档：version 1 -> 2，archived_at 非空，默认列表隐藏。
	archived := true
	p, err = ops.UpdateProject(id, ProjectPatch{Archived: &archived}, 1)
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	if p.ArchivedAt == nil {
		t.Errorf("archived_at=nil, want non-nil")
	}
	if p.Version != 2 {
		t.Errorf("version=%d, want 2", p.Version)
	}
	visible, err := ops.ListProjects(false)
	if err != nil {
		t.Fatalf("list visible: %v", err)
	}
	if len(visible) != 1 || visible[0].ID != id2 {
		t.Errorf("visible=%+v, want only id=%d", visible, id2)
	}
	all, err := ops.ListProjects(true)
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 2 {
		t.Errorf("len(all)=%d, want 2", len(all))
	}

	// 删除：过期 version → ErrVersionConflict。
	if err := ops.DeleteProject(id, 1); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale delete err=%v, want ErrVersionConflict", err)
	}
	if err := ops.DeleteProject(id, 2); err != nil {
		t.Fatalf("delete: %v", err)
	}
	all, err = ops.ListProjects(true)
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(all) != 1 || all[0].ID != id2 {
		t.Errorf("all=%+v, want only id=%d", all, id2)
	}
}

// TestProjectNameRequired：空名 / 纯空白 → ErrProjectNameRequired（invalid_project）。
func TestProjectNameRequired(t *testing.T) {
	ops := New(newStore(t))

	for _, name := range []string{"", "   "} {
		if _, err := ops.CreateProject(ProjectInput{Name: name}); !errors.Is(err, ErrProjectNameRequired) {
			t.Fatalf("create name=%q err=%v, want ErrProjectNameRequired", name, err)
		}
		var de *Error
		if _, err := ops.CreateProject(ProjectInput{Name: ""}); !errors.As(err, &de) || de.Code != "invalid_project" {
			t.Fatalf("err=%v, want code invalid_project", err)
		}
	}

	id, err := ops.CreateProject(ProjectInput{Name: "合法"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	empty := "  "
	if _, err := ops.UpdateProject(id, ProjectPatch{Name: &empty}, 0); !errors.Is(err, ErrProjectNameRequired) {
		t.Fatalf("update empty err=%v, want ErrProjectNameRequired", err)
	}
}

// TestProjectNameTaken：重名（创建或改名）→ ErrProjectNameTaken（project_name_taken）。
func TestProjectNameTaken(t *testing.T) {
	ops := New(newStore(t))

	if _, err := ops.CreateProject(ProjectInput{Name: "重复"}); err != nil {
		t.Fatalf("create first: %v", err)
	}
	if _, err := ops.CreateProject(ProjectInput{Name: "重复"}); !errors.Is(err, ErrProjectNameTaken) {
		t.Fatalf("duplicate create err=%v, want ErrProjectNameTaken", err)
	}
	var de *Error
	if _, err := ops.CreateProject(ProjectInput{Name: "重复"}); !errors.As(err, &de) || de.Code != "project_name_taken" {
		t.Fatalf("err=%v, want code project_name_taken", err)
	}

	id2, err := ops.CreateProject(ProjectInput{Name: "另一个"})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	dup := "重复"
	if _, err := ops.UpdateProject(id2, ProjectPatch{Name: &dup}, 0); !errors.Is(err, ErrProjectNameTaken) {
		t.Fatalf("duplicate rename err=%v, want ErrProjectNameTaken", err)
	}
}
