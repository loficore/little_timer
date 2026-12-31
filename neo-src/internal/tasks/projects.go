package tasks

import (
	"database/sql"
	"errors"
	"strings"

	"little-timer/internal/domain"
	"little-timer/internal/storage"
)

// ProjectInput 是 CreateProject 的入参。
type ProjectInput struct {
	Name       string
	Color      string
	OrderIndex int64
}

// ProjectPatch 是 UpdateProject 的用例级入参。nil 表示不动。
type ProjectPatch struct {
	Name       *string
	Color      *string
	OrderIndex *int64
	Archived   *bool
}

// ListProjects 列出项目(可选包含已归档)。
func (o *Operations) ListProjects(includeArchived bool) ([]domain.Project, error) {
	return o.store.ListProjects(includeArchived)
}

// GetProject 取单个项目;不存在 → ErrNotFound。
func (o *Operations) GetProject(id int64) (domain.Project, error) {
	p, err := o.store.GetProject(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Project{}, ErrNotFound
		}
		return domain.Project{}, err
	}
	if p == nil {
		return domain.Project{}, ErrNotFound
	}
	return *p, nil
}

// CreateProject 建项目:空名 → ErrProjectNameRequired;重名 → ErrProjectNameTaken。
func (o *Operations) CreateProject(in ProjectInput) (int64, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return 0, ErrProjectNameRequired
	}
	if len([]rune(name)) > 100 {
		return 0, &Error{Code: "invalid_project", Message: "project name too long"}
	}
	color := strings.TrimSpace(in.Color)
	if color == "" {
		color = "#6366f1"
	}
	id, err := o.store.CreateProject(name, color, in.OrderIndex)
	if err != nil {
		return 0, mapProjectStoreError(err)
	}
	return id, nil
}

// UpdateProject 更新/归档项目,带乐观锁。
func (o *Operations) UpdateProject(id int64, patch ProjectPatch, version int64) (domain.Project, error) {
	fields := storage.ProjectUpdateFields{
		Color:      patch.Color,
		OrderIndex: patch.OrderIndex,
		Archived:   patch.Archived,
	}
	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" {
			return domain.Project{}, ErrProjectNameRequired
		}
		if len([]rune(name)) > 100 {
			return domain.Project{}, &Error{Code: "invalid_project", Message: "project name too long"}
		}
		fields.Name = &name
	}
	if err := o.store.UpdateProject(id, fields, version); err != nil {
		return domain.Project{}, mapProjectStoreError(err)
	}
	return o.GetProject(id)
}

// DeleteProject 删除项目,带乐观锁。
func (o *Operations) DeleteProject(id, version int64) error {
	if err := o.store.DeleteProject(id, version); err != nil {
		return mapProjectStoreError(err)
	}
	return nil
}

func mapProjectStoreError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, storage.ErrVersionConflict) {
		return ErrVersionConflict
	}
	if errors.Is(err, storage.ErrProjectNameTaken) {
		return ErrProjectNameTaken
	}
	return err
}
