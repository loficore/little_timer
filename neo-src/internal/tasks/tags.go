package tasks

import (
	"database/sql"
	"errors"
	"strings"

	"little-timer/internal/domain"
	"little-timer/internal/storage"
)

const (
	defaultTagColor = "#64748b"
	maxTagNameLen   = 50
)

// ListTags 列出全部标签。
func (o *Operations) ListTags() ([]domain.Tag, error) {
	return o.store.ListTags()
}

// GetTag 取单个标签；不存在 → ErrNotFound。
func (o *Operations) GetTag(id int64) (domain.Tag, error) {
	t, err := o.store.GetTag(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Tag{}, ErrNotFound
		}
		return domain.Tag{}, err
	}
	if t == nil {
		return domain.Tag{}, ErrNotFound
	}
	return *t, nil
}

// CreateTag 建标签：空名 → ErrTagNameRequired；重名 → ErrTagNameTaken。
func (o *Operations) CreateTag(name, color string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, ErrTagNameRequired
	}
	if len([]rune(name)) > maxTagNameLen {
		return 0, &Error{Code: "invalid_tag", Message: "tag name too long"}
	}
	color = strings.TrimSpace(color)
	if color == "" {
		color = defaultTagColor
	}
	id, err := o.store.CreateTag(name, color)
	if err != nil {
		return 0, mapTagStoreError(err)
	}
	return id, nil
}

// DeleteTag 删除标签，带乐观锁。
func (o *Operations) DeleteTag(id, version int64) error {
	if err := o.store.DeleteTag(id, version); err != nil {
		return mapTagStoreError(err)
	}
	return nil
}

func mapTagStoreError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, storage.ErrVersionConflict) {
		return ErrVersionConflict
	}
	if errors.Is(err, storage.ErrTagNameTaken) {
		return ErrTagNameTaken
	}
	return err
}
