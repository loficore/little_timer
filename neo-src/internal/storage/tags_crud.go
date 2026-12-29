package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"little-timer/internal/domain"
)

// TagError 是 tags 持久化层的错误哨兵。
type TagError string

const (
	ErrTagInsertFailed TagError = "tag insert failed"
	ErrTagQueryFailed  TagError = "tag query failed"
	ErrTagDeleteFailed TagError = "tag delete failed"
)

func (e TagError) Error() string { return string(e) }

// ErrTagNameTaken 表示 tags.name 唯一约束冲突（COLLATE NOCASE，大小写不敏感）。
var ErrTagNameTaken = errors.New("tag name taken")

const defaultTagColor = "#64748b"

const tagCols = `id, name, color, version, created_at`

// CreateTag 建一个标签，返回新行 id。color 为空时用默认色 #64748b。
func (c *TaskStore) CreateTag(name, color string) (int64, error) {
	if color == "" {
		color = defaultTagColor
	}
	res, err := c.db.Exec(
		`INSERT INTO tags (name, color) VALUES (?, ?);`,
		name, color,
	)
	if err != nil {
		if isTagUniqueErr(err) {
			return 0, ErrTagNameTaken
		}
		return 0, fmt.Errorf("%w: %v", ErrTagInsertFailed, err)
	}
	return res.LastInsertId()
}

// GetTag 按 id 取一行标签。不存在时返回 sql.ErrNoRows。
func (c *TaskStore) GetTag(id int64) (*domain.Tag, error) {
	t, err := scanTag(c.db.QueryRow(
		`SELECT `+tagCols+` FROM tags WHERE id = ?;`, id,
	))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	return t, nil
}

// GetTagVersion 返回某标签当前的乐观锁 version。
func (c *TaskStore) GetTagVersion(id int64) (int64, error) {
	var v int64
	err := c.db.QueryRow(`SELECT version FROM tags WHERE id = ?;`, id).Scan(&v)
	return v, err
}

// ListTags 按 id 升序列出全部标签。
func (c *TaskStore) ListTags() ([]domain.Tag, error) {
	rows, err := c.db.Query(
		`SELECT ` + tagCols + ` FROM tags ORDER BY id ASC;`,
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTagQueryFailed, err)
	}
	defer rows.Close()
	var out []domain.Tag
	for rows.Next() {
		t, err := scanTag(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// DeleteTag 删除标签，带乐观锁。
//
// 同一事务内显式清理 task_tags（不依赖外键 pragma 是否开启），
// 再删 tags 行；0 行受影响 → ErrVersionConflict。
func (c *TaskStore) DeleteTag(id, version int64) error {
	tx, err := c.db.Begin()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTagDeleteFailed, err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM task_tags WHERE tag_id = ?;`, id); err != nil {
		return fmt.Errorf("%w: %v", ErrTagDeleteFailed, err)
	}
	res, err := tx.Exec(`DELETE FROM tags WHERE id = ? AND version = ?;`, id, version)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTagDeleteFailed, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var cur int64
		_ = tx.QueryRow(`SELECT version FROM tags WHERE id = ?;`, id).Scan(&cur)
		return fmt.Errorf("%w (current=%d)", ErrVersionConflict, cur)
	}
	return tx.Commit()
}

// EnsureTagNames 按名称（大小写不敏感）查找标签，缺失的用默认色创建。
// 返回与去重后名称一一对应的标签 id（保留首次出现的顺序）。
func (c *TaskStore) EnsureTagNames(names []string) ([]int64, error) {
	tx, err := c.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	ids, err := ensureTagNamesTx(tx, names)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

// ensureTagNamesTx 是 EnsureTagNames 的事务内实现，供 SetTaskTags 复用。
func ensureTagNamesTx(tx *sql.Tx, names []string) ([]int64, error) {
	seenIDs := make(map[int64]bool, len(names))
	var ids []int64
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}

		var id int64
		err := tx.QueryRow(
			`SELECT id FROM tags WHERE name = ? COLLATE NOCASE;`, name,
		).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			res, ierr := tx.Exec(
				`INSERT INTO tags (name, color) VALUES (?, ?);`, name, defaultTagColor,
			)
			if ierr != nil {
				if isTagUniqueErr(ierr) {
					if qerr := tx.QueryRow(
						`SELECT id FROM tags WHERE name = ? COLLATE NOCASE;`, name,
					).Scan(&id); qerr != nil {
						return nil, fmt.Errorf("%w: %v", ErrTagInsertFailed, ierr)
					}
				} else {
					return nil, fmt.Errorf("%w: %v", ErrTagInsertFailed, ierr)
				}
			} else {
				if id, ierr = res.LastInsertId(); ierr != nil {
					return nil, fmt.Errorf("%w: %v", ErrTagInsertFailed, ierr)
				}
			}
		} else if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrTagQueryFailed, err)
		}
		if seenIDs[id] {
			continue
		}
		seenIDs[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

// SetTaskTags 全量替换某任务的标签集合；空列表清空。
func (c *TaskStore) SetTaskTags(taskID int64, names []string) error {
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	tagIDs, err := ensureTagNamesTx(tx, names)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM task_tags WHERE task_id = ?;`, taskID); err != nil {
		return fmt.Errorf("%w: %v", ErrTagDeleteFailed, err)
	}
	for _, tagID := range tagIDs {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO task_tags (task_id, tag_id) VALUES (?, ?);`,
			taskID, tagID,
		); err != nil {
			return fmt.Errorf("%w: %v", ErrTagInsertFailed, err)
		}
	}
	return tx.Commit()
}

// GetTaskTags 返回某任务的标签列表（按 tag id 升序）。
func (c *TaskStore) GetTaskTags(taskID int64) ([]domain.Tag, error) {
	rows, err := c.db.Query(
		`SELECT tg.id, tg.name, tg.color, tg.version, tg.created_at
		 FROM task_tags tt JOIN tags tg ON tg.id = tt.tag_id
		 WHERE tt.task_id = ? ORDER BY tg.id ASC;`, taskID,
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTagQueryFailed, err)
	}
	defer rows.Close()
	var out []domain.Tag
	for rows.Next() {
		t, err := scanTag(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// taskTagsBatchChunk 是单条 `IN (?,…)` 查询的占位符上限（与 subtask 批次一致）。
const taskTagsBatchChunk = 900

// ListTaskTagsBatch 一次查出多个任务的标签，按 task_id 分组返回。
// 没有标签的任务不出现在 map 里；taskIDs 为空时返回空 map。
func (c *TaskStore) ListTaskTagsBatch(taskIDs []int64) (map[int64][]domain.Tag, error) {
	out := make(map[int64][]domain.Tag, len(taskIDs))
	for start := 0; start < len(taskIDs); start += taskTagsBatchChunk {
		chunk := taskIDs[start:min(start+taskTagsBatchChunk, len(taskIDs))]
		placeholders := strings.Repeat("?,", len(chunk)-1) + "?"
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := c.db.Query(
			`SELECT tt.task_id, tg.id, tg.name, tg.color, tg.version, tg.created_at
			 FROM task_tags tt JOIN tags tg ON tg.id = tt.tag_id
			 WHERE tt.task_id IN (`+placeholders+`)
			 ORDER BY tt.task_id, tg.id;`,
			args...,
		)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrTagQueryFailed, err)
		}
		for rows.Next() {
			var taskID int64
			var t domain.Tag
			if err := rows.Scan(&taskID, &t.ID, &t.Name, &t.Color, &t.Version, &t.CreatedAt); err != nil {
				rows.Close()
				return nil, fmt.Errorf("%w: %v", ErrTagQueryFailed, err)
			}
			out[taskID] = append(out[taskID], t)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrTagQueryFailed, err)
		}
	}
	return out, nil
}

func scanTag(row rowScanner) (*domain.Tag, error) {
	var t domain.Tag
	if err := row.Scan(
		&t.ID, &t.Name, &t.Color, &t.Version, &t.CreatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, fmt.Errorf("%w: %v", ErrTagQueryFailed, err)
	}
	return &t, nil
}

func isTagUniqueErr(err error) bool {
	return strings.Contains(err.Error(), "UNIQUE constraint failed: tags.name")
}
