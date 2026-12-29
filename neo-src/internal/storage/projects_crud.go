package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"little-timer/internal/domain"
)

// ProjectError 是 projects 持久化层的错误哨兵。
type ProjectError string

const (
	ErrProjectInsertFailed ProjectError = "project insert failed"
	ErrProjectUpdateFailed ProjectError = "project update failed"
	ErrProjectQueryFailed  ProjectError = "project query failed"
	ErrProjectDeleteFailed ProjectError = "project delete failed"
)

func (e ProjectError) Error() string { return string(e) }

// ErrProjectNameTaken 表示 projects.name 唯一约束冲突。
var ErrProjectNameTaken = errors.New("project name taken")

// ProjectUpdateFields 携带可选的更新字段。nil 表示不动。
type ProjectUpdateFields struct {
	Name       *string
	Color      *string
	OrderIndex *int64
	Archived   *bool
}

// CreateProject 建一个项目,返回新行 id。color 为空时用默认色。
func (c *TaskStore) CreateProject(name, color string, orderIndex int64) (int64, error) {
	if color == "" {
		color = "#6366f1"
	}
	res, err := c.db.Exec(
		`INSERT INTO projects (name, color, order_index) VALUES (?, ?, ?);`,
		name, color, orderIndex,
	)
	if err != nil {
		if isProjectUniqueErr(err) {
			return 0, ErrProjectNameTaken
		}
		return 0, fmt.Errorf("%w: %v", ErrProjectInsertFailed, err)
	}
	return res.LastInsertId()
}

// GetProject 按 id 取一行项目。不存在时返回 sql.ErrNoRows。
func (c *TaskStore) GetProject(id int64) (*domain.Project, error) {
	p, err := scanProject(c.db.QueryRow(
		`SELECT `+projectCols+` FROM projects WHERE id = ?;`, id,
	))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, err
	}
	return p, nil
}

// GetProjectVersion 返回某项目当前的乐观锁 version。
func (c *TaskStore) GetProjectVersion(id int64) (int64, error) {
	var v int64
	err := c.db.QueryRow(`SELECT version FROM projects WHERE id = ?;`, id).Scan(&v)
	return v, err
}

// ListProjects 列出项目。includeArchived=false 时隐藏 archived_at 非空的行。
func (c *TaskStore) ListProjects(includeArchived bool) ([]domain.Project, error) {
	q := `SELECT ` + projectCols + ` FROM projects`
	if !includeArchived {
		q += ` WHERE archived_at IS NULL`
	}
	q += ` ORDER BY order_index ASC, id ASC;`
	rows, err := c.db.Query(q)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrProjectQueryFailed, err)
	}
	defer rows.Close()
	var out []domain.Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// UpdateProject 按指针语义更新项目,带乐观锁。0 行受影响 → ErrVersionConflict。
func (c *TaskStore) UpdateProject(id int64, fields ProjectUpdateFields, version int64) error {
	var sets []string
	var args []any
	add := func(col string, v any) {
		sets = append(sets, col+" = ?")
		args = append(args, v)
	}
	if fields.Name != nil {
		add("name", *fields.Name)
	}
	if fields.Color != nil {
		add("color", *fields.Color)
	}
	if fields.OrderIndex != nil {
		add("order_index", *fields.OrderIndex)
	}
	if fields.Archived != nil {
		if *fields.Archived {
			sets = append(sets, "archived_at = CURRENT_TIMESTAMP")
		} else {
			add("archived_at", nil)
		}
	}
	if len(sets) == 0 {
		return nil
	}
	sets = append(sets, "version = ?")
	args = append(args, version+1, id, version)
	sets = append(sets, "updated_at = CURRENT_TIMESTAMP")

	q := "UPDATE projects SET " + joinComma(sets) + " WHERE id = ? AND version = ?"
	res, err := c.db.Exec(q, args...)
	if err != nil {
		if isProjectUniqueErr(err) {
			return ErrProjectNameTaken
		}
		return fmt.Errorf("%w: %v", ErrProjectUpdateFailed, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		cur, _ := c.GetProjectVersion(id)
		return fmt.Errorf("%w (current=%d)", ErrVersionConflict, cur)
	}
	return nil
}

// DeleteProject 删除项目(任务 project_id 由 FK ON DELETE SET NULL 解绑),带乐观锁。
func (c *TaskStore) DeleteProject(id, version int64) error {
	res, err := c.db.Exec(
		`DELETE FROM projects WHERE id = ? AND version = ?;`, id, version,
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrProjectDeleteFailed, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		cur, _ := c.GetProjectVersion(id)
		return fmt.Errorf("%w (current=%d)", ErrVersionConflict, cur)
	}
	return nil
}

const projectCols = `id, name, color, order_index, archived_at, version, created_at, updated_at`

func scanProject(row rowScanner) (*domain.Project, error) {
	var p domain.Project
	var archivedAt sql.NullTime
	if err := row.Scan(
		&p.ID, &p.Name, &p.Color, &p.OrderIndex, &archivedAt,
		&p.Version, &p.CreatedAt, &p.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sql.ErrNoRows
		}
		return nil, fmt.Errorf("%w: %v", ErrProjectQueryFailed, err)
	}
	if archivedAt.Valid {
		v := archivedAt.Time
		p.ArchivedAt = &v
	}
	return &p, nil
}

func isProjectUniqueErr(err error) bool {
	return strings.Contains(err.Error(), "UNIQUE constraint failed: projects.name")
}
