// Package storage —— TaskStore：tasks 表 + 子任务(tasks.parent_id 关联)的统一 CRUD。
//
// 设计要点：
//
//   - 子任务通过 parent_id 关联到顶层 task(自引用树,非独立子表);
//   - 字段更新走指针语义(nil = 不动),避免零值覆盖;
//   - 所有修改走 version 乐观锁。
package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"little-timer/internal/domain"
)

// TaskError 是任务/子任务持久化层的错误哨兵。
type TaskError string

const (
	ErrTaskInsertFailed TaskError = "task insert failed"
	ErrTaskUpdateFailed TaskError = "task update failed"
	ErrTaskQueryFailed  TaskError = "task query failed"
	ErrTaskDeleteFailed TaskError = "task delete failed"
)

// Error 让 TaskError 实现 error 接口(与其他 sentinel 类型一致)。
// (HabitError 用的是同构写法,详见 habit.go。)
func (e TaskError) Error() string { return string(e) }

// ErrVersionConflict 标记乐观锁 WHERE id=? AND version=? 命中 0 行;
// 错误通过 fmt.Errorf("%w (current=%d)", ...) 包裹当前 server 端 version
// (便于客户端重新拉取并回写),handler 据此返 409 Conflict。
var ErrVersionConflict = errors.New("task version conflict")

// TaskUpdateFields 携带可选的更新字段。指针为 nil 表示不动;Clear* 标志
// 为 true 表示把对应列显式置 NULL/重置(覆盖之前的值)。
type TaskUpdateFields struct {
	Title               *string
	Notes               *string
	DueDate             *string
	ClearDueDate        bool
	Status              *domain.TaskStatus
	ParentID            *int64
	ClearParentID       bool
	ScheduledStart      *int64
	ClearScheduledStart bool
	ScheduledEnd        *int64
	ClearScheduledEnd   bool
	Pinned              *bool
	OrderIndex          *int64
	EstimatedMinutes    *int64
	// v11:5 维调度评分字段(见 scheduler 设计 §3.1)。nil = 不动。
	PriorityScore  *int
	UrgencyScore   *int
	EnergyRequired *int
	ContextTag     *string
	// BlockedBy / ClearBlockedBy: blocked_by 列是 JSON 数组;Pointer 设置
	// 时把切片 marshal 为 JSON 写入;ClearBlockedBy=true 显式重置为 '[]'。
	BlockedBy      *[]int64
	ClearBlockedBy bool
	// v13:项目/完成时间/重复字段。
	ProjectID            *int64
	ClearProjectID       bool
	CompletedAt          *time.Time
	ClearCompletedAt     bool
	RecurrenceRule       *string
	ClearRecurrenceRule  bool
	RecurrenceCount      *int
	RecurrenceUntil      *string
	ClearRecurrenceUntil bool
	RecurrenceSeriesID   *int64
	// Touch 让"只改了 task_tags（不在 tasks 行内）"的更新也能走版本乐观锁
	// 并 bump version；SET 子句仅含 version/updated_at。
	Touch bool
}

// TaskListFilter 是 ListTasksFiltered 的筛选条件。
type TaskListFilter struct {
	Status          string
	ParentID        *int64
	ProjectID       *int64
	Tag             string
	Query           string
	DueFrom         *string
	DueTo           *string
	ScheduledFrom   *int64
	ScheduledTo     *int64
	BlockedOnly     bool
	IncludeArchived bool
	Limit           int
	Offset          int
}

// RecurrenceNext 是完成重复任务时克隆下一实例所需的字段集合。
//
// TagNames 语义：非 nil 时按名称 ensure 并建立 task_tags 关联；nil 时沿用
// 原任务的标签关联（直接复制 task_tags）。Source / 状态 / version 等由
// CompleteRecurringTask 内部固定处理。
type RecurrenceNext struct {
	Title            string
	Notes            string
	ProjectID        *int64
	TagNames         []string
	EstimatedMinutes int64
	PriorityScore    int
	UrgencyScore     int
	EnergyRequired   int
	ContextTag       string
	BlockedBy        []int64
	RecurrenceRule   string
	RecurrenceCount  int
	RecurrenceUntil  *string
	SeriesID         int64
	DueDate          *string
	ScheduledStart   *int64
	ScheduledEnd     *int64
}

// SubtaskUpdateFields 是子任务的更新字段集合。
type SubtaskUpdateFields struct {
	Title            *string
	Status           *domain.SubtaskStatus
	EstimatedMinutes *int64
	OrderIndex       *int64
}

// TaskStore 操作 tasks 表。
type TaskStore struct {
	db *sql.DB
}

// NewTaskStore 返回空的 TaskStore。SetDB 由 SqliteManager 调用。
func NewTaskStore() *TaskStore { return &TaskStore{} }

// SetDB 接入 *sql.DB。
func (c *TaskStore) SetDB(db *sql.DB) { c.db = db }

// CreateTask 建一条顶层 task(title 入库,其余列取默认值)。
func (c *TaskStore) CreateTask(title, source string) (int64, error) {
	res, err := c.db.Exec(
		`INSERT INTO tasks (title, source, status) VALUES (?, ?, 'inbox');`,
		title, source,
	)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrTaskInsertFailed, err)
	}
	return res.LastInsertId()
}

// GetTask 按 ID 取一行任务 + 它的全部子任务(按 order_index, id 排序)。
func (c *TaskStore) GetTask(id int64) (*domain.TaskRow, []domain.SubtaskRow, error) {
	task, err := scanTask(c.db.QueryRow(
		`SELECT `+taskCols+` FROM tasks WHERE id = ?;`, id,
	))
	if err != nil {
		return nil, nil, err
	}
	rows, err := c.db.Query(
		`SELECT `+subtaskCols+` FROM tasks
		 WHERE parent_id = ?
		 ORDER BY order_index ASC, id ASC;`, id,
	)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var subs []domain.SubtaskRow
	for rows.Next() {
		s, err := scanSubtaskRow(rows)
		if err != nil {
			return nil, nil, err
		}
		subs = append(subs, s)
	}
	return task, subs, rows.Err()
}

// ListTopLevel 列顶层任务(parent_id IS NULL)。
//
// `status` 为空表示不过滤;默认隐藏 archived。
func (c *TaskStore) ListTopLevel(status string, limit, offset int) ([]domain.TaskRow, error) {
	return c.ListTasks(status, nil, limit, offset)
}

// ListTasks 列出任务。parentID 为 nil 时相当于 ListTopLevel(顶层);
// 非 nil 时过滤到指定父任务的直接子任务。`status` 为空表示不过滤;
// 默认隐藏 archived。
func (c *TaskStore) ListTasks(status string, parentID *int64, limit, offset int) ([]domain.TaskRow, error) {
	return c.ListTasksFiltered(TaskListFilter{
		Status:   status,
		ParentID: parentID,
		Limit:    limit,
		Offset:   offset,
	})
}

// escapeLike 把 LIKE 模式中的 `\` / `%` / `_` 转义为字面量（配合 ESCAPE '\'）。
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// ListTasksFiltered 按筛选条件列出任务（SQL 全部参数化）。
//
//   - ParentID 为 nil → 顶层任务(parent_id IS NULL)，非 nil → 其直接子任务；
//   - Status 为空且 !IncludeArchived → 隐藏 archived；
//   - Tag 按标签名（大小写不敏感）过滤；Query 对 title/notes 做 LIKE
//     子串匹配（转义 `%`/`_`/`\`）；
//   - BlockedOnly → 存在未完成 blocker（status != 'done'）。
func (c *TaskStore) ListTasksFiltered(f TaskListFilter) ([]domain.TaskRow, error) {
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + taskCols + ` FROM tasks WHERE `
	args := []any{}
	if f.ParentID != nil {
		q += `parent_id = ?`
		args = append(args, *f.ParentID)
	} else {
		q += `parent_id IS NULL`
	}
	if f.Status != "" {
		q += ` AND status = ?`
		args = append(args, f.Status)
	} else if !f.IncludeArchived {
		q += ` AND status != 'archived'`
	}
	if f.ProjectID != nil {
		q += ` AND project_id = ?`
		args = append(args, *f.ProjectID)
	}
	if f.Tag != "" {
		q += ` AND EXISTS (SELECT 1 FROM task_tags tt JOIN tags tg ON tg.id = tt.tag_id` +
			` WHERE tt.task_id = tasks.id AND tg.name = ? COLLATE NOCASE)`
		args = append(args, f.Tag)
	}
	if f.Query != "" {
		pattern := `%` + escapeLike(f.Query) + `%`
		q += ` AND (title LIKE ? ESCAPE '\' OR notes LIKE ? ESCAPE '\')`
		args = append(args, pattern, pattern)
	}
	if f.DueFrom != nil {
		q += ` AND due_date >= ?`
		args = append(args, *f.DueFrom)
	}
	if f.DueTo != nil {
		q += ` AND due_date <= ?`
		args = append(args, *f.DueTo)
	}
	if f.ScheduledFrom != nil {
		q += ` AND scheduled_start >= ?`
		args = append(args, *f.ScheduledFrom)
	}
	if f.ScheduledTo != nil {
		q += ` AND scheduled_start <= ?`
		args = append(args, *f.ScheduledTo)
	}
	if f.BlockedOnly {
		q += ` AND EXISTS (SELECT 1 FROM json_each(tasks.blocked_by) je` +
			` JOIN tasks b ON b.id = je.value WHERE b.status != 'done')`
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?;`
	args = append(args, limit, offset)

	rows, err := c.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
	}
	defer rows.Close()
	var out []domain.TaskRow
	for rows.Next() {
		t, err := scanTaskRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ListSubtasks 取指定 task 的全部子任务。
func (c *TaskStore) ListSubtasks(taskID int64) ([]domain.SubtaskRow, error) {
	rows, err := c.db.Query(
		`SELECT `+subtaskCols+` FROM tasks WHERE parent_id = ? ORDER BY order_index, id;`,
		taskID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SubtaskRow
	for rows.Next() {
		s, err := scanSubtaskRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// subtaskBatchChunk 是单条 `IN (?,…)` 查询的占位符上限。
//
// SQLite 的绑定变量上限老版本是 999(SQLITE_MAX_VARIABLE_NUMBER),这里取
// 900 留余量;调用方一次传更长的 ID 列表时按块分批查,最后合并结果。
const subtaskBatchChunk = 900

// ListSubtasksBatch 一次查出多个父任务的子任务,按 parent_id 分组返回。
//
// 组内顺序与 ListSubtasks 一致(order_index, id);没有子任务的父任务不出现在
// map 里(取值得到 nil 切片)。parentIDs 为空时直接返回空 map,不拼 `IN ()`。
func (c *TaskStore) ListSubtasksBatch(parentIDs []int64) (map[int64][]domain.SubtaskRow, error) {
	out := make(map[int64][]domain.SubtaskRow, len(parentIDs))
	for start := 0; start < len(parentIDs); start += subtaskBatchChunk {
		chunk := parentIDs[start:min(start+subtaskBatchChunk, len(parentIDs))]
		placeholders := strings.Repeat("?,", len(chunk)-1) + "?"
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := c.db.Query(
			`SELECT `+subtaskCols+` FROM tasks
			 WHERE parent_id IN (`+placeholders+`)
			 ORDER BY parent_id, order_index, id;`,
			args...,
		)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
		}
		for rows.Next() {
			s, err := scanSubtaskRow(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out[s.TaskID] = append(out[s.TaskID], s)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
		}
	}
	return out, nil
}

// GetTaskVersion 返回某 task 当前的乐观锁 version(读 tasks.version 单列)。
// 供内部 helper 在写之前取当前 server 版本。sql.ErrNoRows 在 task
// 不存在时返回(由 caller 决定如何处理)。
func (c *TaskStore) GetTaskVersion(id int64) (int64, error) {
	var v int64
	err := c.db.QueryRow(`SELECT version FROM tasks WHERE id = ?;`, id).Scan(&v)
	return v, err
}

// dbExecer 是 *sql.DB 与 *sql.Tx 都满足的方法集合,作为 updateWithVersion
// 集中函数的入参,避免在事务 / 非事务路径上复制 SQL。
type dbExecer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// updateWithVersion 是 UpdateTask / UpdateTaskTx 共享的中心函数:
//
//   - 把 TaskUpdateFields 拼成 SET ...,version=?,updated_at=CURRENT_TIMESTAMP
//     WHERE id = ? AND version = ? 的 SQL,version 自增 version+1;
//   - 0 行受影响 → 用 fmt.Errorf("%w (current=%d)", ErrVersionConflict, cur)
//     包裹当前 server 版本(handler 据此返 409,UI 据此提示用户刷新);
//   - task 不存在时 GetTaskVersion 返 sql.ErrNoRows → current=0,仍以
//     ErrVersionConflict 形式返回(上层只关心乐观锁语义)。
//
// 集中化的目的是 review focus #1 —— 任何"修改 tasks 行"的 SQL 都应走这条;
//
//	无 SQL 重复 / 无遗漏挂载新字段。
func (c *TaskStore) updateWithVersion(exec dbExecer, id int64, fields TaskUpdateFields, version int64) error {
	sets, args := buildTaskUpdateSets(fields)
	if len(sets) == 0 && !fields.Touch {
		// 空操作:不写 version(避免客户端传空 body 也算"成功并 bump 版本")。
		return nil
	}
	// SET clause 自增 version;WHERE 子句用 caller 提供的期望版本。
	sets = append(sets, "version = ?")
	args = append(args, version+1, id, version)
	sets = append(sets, "updated_at = CURRENT_TIMESTAMP")

	q := "UPDATE tasks SET " + joinComma(sets) + " WHERE id = ? AND version = ?"
	res, err := exec.Exec(q, args...)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTaskUpdateFailed, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		cur, _ := c.GetTaskVersion(id)
		return fmt.Errorf("%w (current=%d)", ErrVersionConflict, cur)
	}
	return nil
}

// UpdateTask 按指针语义更新 fields 中显式给出的列,带乐观锁(version 入参)。
//
// 调用前 caller 必须取到当前 server 端 version;落库后 version 自增;
// 0 行受影响 → ErrVersionConflict + 当前 version。
func (c *TaskStore) UpdateTask(id int64, fields TaskUpdateFields, version int64) error {
	return c.updateWithVersion(c.db, id, fields, version)
}

// UpdateTaskTx 是 UpdateTask 的事务变体,语义完全一致 —— 共享 updateWithVersion
// 中心函数,无 SQL 分叉。供 scheduler 事务里调用。
func (c *TaskStore) UpdateTaskTx(tx *sql.Tx, id int64, fields TaskUpdateFields, version int64) error {
	return c.updateWithVersion(tx, id, fields, version)
}

// CompleteRecurringTask 在单个事务内完成重复任务：
//
//  1. 按乐观锁更新原任务（UPDATE ... WHERE id=? AND version=?，0 行 → ErrVersionConflict，
//     事务回滚，不插入下一实例）；
//  2. next 非 nil 时插入下一实例（status='active'、version=0、completed_at=NULL、
//     source 继承原任务、parent_id=NULL、recurrence_series_id=next.SeriesID），
//     并复制/关联标签。
//
// 返回下一实例 id（next 为 nil 时为 nil）。
func (c *TaskStore) CompleteRecurringTask(id int64, fields TaskUpdateFields, version int64, next *RecurrenceNext) (nextID *int64, err error) {
	tx, err := c.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if err = c.updateWithVersion(tx, id, fields, version); err != nil {
		return nil, err
	}
	if next == nil {
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return nil, nil
	}

	var source string
	if err = tx.QueryRow(`SELECT source FROM tasks WHERE id = ?;`, id).Scan(&source); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
	}

	blocked := next.BlockedBy
	if blocked == nil {
		blocked = []int64{}
	}
	blockedJSON, merr := json.Marshal(blocked)
	if merr != nil {
		blockedJSON = []byte("[]")
	}

	const insertNextSQL = `INSERT INTO tasks (
		parent_id, title, notes, status, due_date, scheduled_start, scheduled_end,
		source, estimated_minutes, priority_score, urgency_score, energy_required,
		context_tag, blocked_by, project_id, recurrence_rule, recurrence_count,
		recurrence_until, recurrence_series_id, version, completed_at
	) VALUES (
		NULL, ?, ?, 'active', ?, ?, ?,
		?, ?, ?, ?, ?,
		?, ?, ?, ?, ?,
		?, ?, 0, NULL
	);`
	res, err := tx.Exec(insertNextSQL,
		next.Title, next.Notes,
		nullableString(next.DueDate), nullableInt64(next.ScheduledStart), nullableInt64(next.ScheduledEnd),
		source, next.EstimatedMinutes, next.PriorityScore, next.UrgencyScore, next.EnergyRequired,
		next.ContextTag, string(blockedJSON), nullableInt64(next.ProjectID),
		next.RecurrenceRule, next.RecurrenceCount, nullableString(next.RecurrenceUntil), next.SeriesID,
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTaskInsertFailed, err)
	}
	newID, lerr := res.LastInsertId()
	if lerr != nil {
		return nil, fmt.Errorf("%w: %v", ErrTaskInsertFailed, lerr)
	}

	if next.TagNames != nil {
		tagIDs, terr := ensureTagNamesTx(tx, next.TagNames)
		if terr != nil {
			return nil, terr
		}
		for _, tagID := range tagIDs {
			if _, ierr := tx.Exec(
				`INSERT OR IGNORE INTO task_tags (task_id, tag_id) VALUES (?, ?);`,
				newID, tagID,
			); ierr != nil {
				return nil, fmt.Errorf("%w: %v", ErrTagInsertFailed, ierr)
			}
		}
	} else {
		if _, cerr := tx.Exec(
			`INSERT OR IGNORE INTO task_tags (task_id, tag_id)
			 SELECT ?, tag_id FROM task_tags WHERE task_id = ?;`,
			newID, id,
		); cerr != nil {
			return nil, fmt.Errorf("%w: %v", ErrTagInsertFailed, cerr)
		}
	}

	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &newID, nil
}

// CountSeries 返回同一重复系列（recurrence_series_id = seriesID）的任务行数。
func (c *TaskStore) CountSeries(seriesID int64) (int, error) {
	var n int
	if err := c.db.QueryRow(
		`SELECT COUNT(*) FROM tasks WHERE recurrence_series_id = ?;`, seriesID,
	).Scan(&n); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
	}
	return n, nil
}

// ListBlockedByEdges 返回所有任务的 blocked_by 邻接表（task id → blocked_by 列表）。
//
// 空/非数组 JSON 跳过；供用例层做 blocked_by 成环检测（SQL 全部参数化，
// 本查询无参数）。
func (c *TaskStore) ListBlockedByEdges() (map[int64][]int64, error) {
	rows, err := c.db.Query(`SELECT id, blocked_by FROM tasks;`)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
	}
	defer rows.Close()
	out := make(map[int64][]int64)
	for rows.Next() {
		var id int64
		var raw sql.NullString
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
		}
		if !raw.Valid || raw.String == "" {
			continue
		}
		var ids []int64
		if jerr := json.Unmarshal([]byte(raw.String), &ids); jerr != nil {
			continue
		}
		if len(ids) > 0 {
			out[id] = ids
		}
	}
	return out, rows.Err()
}

// GetTaskStatuses 批量查询指定 id 的任务状态；不存在的 id 不出现在结果 map 中。
// 大列表按 subtaskBatchChunk 分批查询，保持 SQLite 绑定变量上限安全。
func (c *TaskStore) GetTaskStatuses(ids []int64) (map[int64]domain.TaskStatus, error) {
	out := make(map[int64]domain.TaskStatus, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	unique := make([]int64, 0, len(ids))
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	for start := 0; start < len(unique); start += subtaskBatchChunk {
		chunk := unique[start:min(start+subtaskBatchChunk, len(unique))]
		placeholders := strings.Repeat("?,", len(chunk)-1) + "?"
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := c.db.Query(
			`SELECT id, status FROM tasks WHERE id IN (`+placeholders+`);`, args...,
		)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
		}
		for rows.Next() {
			var id int64
			var status string
			if serr := rows.Scan(&id, &status); serr != nil {
				rows.Close()
				return nil, fmt.Errorf("%w: %v", ErrTaskQueryFailed, serr)
			}
			out[id] = domain.TaskStatus(status)
		}
		rerr := rows.Err()
		rows.Close()
		if rerr != nil {
			return nil, fmt.Errorf("%w: %v", ErrTaskQueryFailed, rerr)
		}
	}
	return out, nil
}

// SetSeriesID 仅更新 recurrence_series_id，不 bump version（用于创建时回填）。
func (c *TaskStore) SetSeriesID(id, seriesID int64) error {
	if _, err := c.db.Exec(
		`UPDATE tasks SET recurrence_series_id = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?;`,
		seriesID, id,
	); err != nil {
		return fmt.Errorf("%w: %v", ErrTaskUpdateFailed, err)
	}
	return nil
}

func nullableString(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullableInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

// buildTaskUpdateSets 把 TaskUpdateFields 翻译成 SET clause 片段与对应参数。
// 单独抽出便于 review & 复用,集中函数保证无字段遗漏。
func buildTaskUpdateSets(fields TaskUpdateFields) (sets []string, args []any) {
	add := func(col string, v any) {
		sets = append(sets, col+" = ?")
		args = append(args, v)
	}
	if fields.Title != nil {
		add("title", *fields.Title)
	}
	if fields.Notes != nil {
		add("notes", *fields.Notes)
	}
	if fields.ClearDueDate {
		add("due_date", nil)
	} else if fields.DueDate != nil {
		add("due_date", *fields.DueDate)
	}
	if fields.Status != nil {
		add("status", string(*fields.Status))
	}
	if fields.ClearParentID {
		add("parent_id", nil)
	} else if fields.ParentID != nil {
		add("parent_id", *fields.ParentID)
	}
	if fields.ClearScheduledStart {
		add("scheduled_start", nil)
	} else if fields.ScheduledStart != nil {
		add("scheduled_start", *fields.ScheduledStart)
	}
	if fields.ClearScheduledEnd {
		add("scheduled_end", nil)
	} else if fields.ScheduledEnd != nil {
		add("scheduled_end", *fields.ScheduledEnd)
	}
	if fields.Pinned != nil {
		add("pinned", boolToInt(*fields.Pinned))
	}
	if fields.OrderIndex != nil {
		add("order_index", *fields.OrderIndex)
	}
	if fields.EstimatedMinutes != nil {
		add("estimated_minutes", *fields.EstimatedMinutes)
	}
	if fields.PriorityScore != nil {
		add("priority_score", *fields.PriorityScore)
	}
	if fields.UrgencyScore != nil {
		add("urgency_score", *fields.UrgencyScore)
	}
	if fields.EnergyRequired != nil {
		add("energy_required", *fields.EnergyRequired)
	}
	if fields.ContextTag != nil {
		add("context_tag", *fields.ContextTag)
	}
	if fields.ClearBlockedBy {
		// 显式重置为 '[]',保证 CHECK(json_valid) 约束始终成立。
		add("blocked_by", "[]")
	} else if fields.BlockedBy != nil {
		b, err := json.Marshal(*fields.BlockedBy)
		if err != nil {
			// 编码失败(应不会发生 —— []int64 序列化为 JSON 数组总是合法),
			// 仍以 NULL 写入避免 CHECK 约束触发 panic。
			add("blocked_by", nil)
		} else {
			add("blocked_by", string(b))
		}
	}
	if fields.ClearProjectID {
		add("project_id", nil)
	} else if fields.ProjectID != nil {
		add("project_id", *fields.ProjectID)
	}
	if fields.ClearCompletedAt {
		add("completed_at", nil)
	} else if fields.CompletedAt != nil {
		add("completed_at", *fields.CompletedAt)
	}
	if fields.ClearRecurrenceRule {
		// recurrence_rule 是 NOT NULL DEFAULT ''，清空即写空串。
		add("recurrence_rule", "")
	} else if fields.RecurrenceRule != nil {
		add("recurrence_rule", *fields.RecurrenceRule)
	}
	if fields.RecurrenceCount != nil {
		add("recurrence_count", *fields.RecurrenceCount)
	}
	if fields.ClearRecurrenceUntil {
		add("recurrence_until", nil)
	} else if fields.RecurrenceUntil != nil {
		add("recurrence_until", *fields.RecurrenceUntil)
	}
	if fields.RecurrenceSeriesID != nil {
		add("recurrence_series_id", *fields.RecurrenceSeriesID)
	}
	return sets, args
}

// SetTaskStatus 更新 status 与 updated_at。
func (c *TaskStore) SetTaskStatus(id int64, status domain.TaskStatus) error {
	_, err := c.db.Exec(
		`UPDATE tasks SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?;`,
		string(status), id,
	)
	return err
}

// DeleteTask 删除一条任务(级联到子任务),带乐观锁。
//
// `version` 为调用方期望的 server 端版本。0 行受影响 → ErrVersionConflict
// 并附当前 server 版本(handler 据此返 409,UI 据此提示用户刷新)。
//
// `version < 0` 是非法值 —— ConflictGuard 已保证请求层 >= 0。
func (c *TaskStore) DeleteTask(id int64, version int64) error {
	res, err := c.db.Exec(
		`DELETE FROM tasks WHERE id = ? AND version = ?;`,
		id, version,
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTaskDeleteFailed, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		cur, _ := c.GetTaskVersion(id)
		return fmt.Errorf("%w (current=%d)", ErrVersionConflict, cur)
	}
	return nil
}

// CreateSubtask 建一条子任务(parent_id 指向顶层 task)。
func (c *TaskStore) CreateSubtask(taskID int64, title string, estMin int, dueDate *string, orderIndex int) (int64, error) {
	var due any
	if dueDate != nil {
		due = *dueDate
	}
	res, err := c.db.Exec(
		`INSERT INTO tasks (parent_id, title, estimated_minutes, due_date, order_index, source, status)
		 VALUES (?, ?, ?, ?, ?, 'manual', 'active');`,
		taskID, title, estMin, due, orderIndex,
	)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrTaskInsertFailed, err)
	}
	return res.LastInsertId()
}

// buildSubtaskUpdateSets 把 SubtaskUpdateFields 翻译成 SET clause 片段与对应
// 参数。集中函数保证无字段遗漏;updateSubtaskWithVersion 与未来其它变体
// 共享同一拼装逻辑。
func buildSubtaskUpdateSets(fields SubtaskUpdateFields) (sets []string, args []any) {
	add := func(col string, v any) {
		sets = append(sets, col+" = ?")
		args = append(args, v)
	}
	if fields.Title != nil {
		add("title", *fields.Title)
	}
	if fields.Status != nil {
		add("status", string(*fields.Status))
	}
	if fields.EstimatedMinutes != nil {
		add("estimated_minutes", *fields.EstimatedMinutes)
	}
	if fields.OrderIndex != nil {
		add("order_index", *fields.OrderIndex)
	}
	return sets, args
}

// updateSubtaskWithVersion 是 UpdateSubtask / UpdateSubtaskTx 共享的中心函数:
//
//   - 拼装 SubtaskUpdateFields → SET ... clause;
//   - SET 自增 version,WHERE 子句带 `id = ? AND parent_id IS NOT NULL AND version = ?`
//     —— parent_id IS NOT NULL 防止误把 id 当顶层 task 改掉;
//   - 0 行受影响 → ErrVersionConflict(带当前 server 版本,handler 据此返 409)。
//
// 子任务本身也是 tasks 表的一行(带 parent_id 与 version),所以乐观锁与
// 顶层 task 走的是同一列(version);冲突判定语义完全一致。
func (c *TaskStore) updateSubtaskWithVersion(exec dbExecer, id int64, fields SubtaskUpdateFields, version int64) error {
	sets, args := buildSubtaskUpdateSets(fields)
	if len(sets) == 0 {
		// 空操作:不写 version(避免客户端传空 body 也算"成功并 bump 版本")。
		return nil
	}
	sets = append(sets, "version = ?")
	args = append(args, version+1, id, version)
	sets = append(sets, "updated_at = CURRENT_TIMESTAMP")

	q := "UPDATE tasks SET " + joinComma(sets) +
		" WHERE id = ? AND parent_id IS NOT NULL AND version = ?"
	res, err := exec.Exec(q, args...)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTaskUpdateFailed, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		// 子任务也是 tasks 行,GetTaskVersion 在这里复用(列同源)。
		cur, _ := c.GetTaskVersion(id)
		return fmt.Errorf("%w (current=%d)", ErrVersionConflict, cur)
	}
	return nil
}

// UpdateSubtask 按指针语义更新子任务,带乐观锁。语义与 UpdateTask 对齐:
// 调用前 caller 必须取到当前 server 端 version,落库后 version 自增;
// 0 行受影响 → ErrVersionConflict + 当前 version。
func (c *TaskStore) UpdateSubtask(id int64, fields SubtaskUpdateFields, version int64) error {
	return c.updateSubtaskWithVersion(c.db, id, fields, version)
}

// UpdateSubtaskTx 是 UpdateSubtask 的事务变体,语义完全一致 —— 共享
// updateSubtaskWithVersion 中心函数,无 SQL 分叉。
func (c *TaskStore) UpdateSubtaskTx(tx *sql.Tx, id int64, fields SubtaskUpdateFields, version int64) error {
	return c.updateSubtaskWithVersion(tx, id, fields, version)
}

// DeleteSubtask 删除一条子任务(必须 parent_id 非空,误删顶层有 FK 兜底)。
func (c *TaskStore) DeleteSubtask(id int64) error {
	_, err := c.db.Exec(`DELETE FROM tasks WHERE id = ? AND parent_id IS NOT NULL;`, id)
	return err
}

// BumpTaskVersionTx 在 tx 里原子地把 task version 自增 +1(乐观锁闸门)。
//   - 0 行受影响 → ErrVersionConflict 并附带当前 server 端 version(handler 据此返 409)。
func (c *TaskStore) BumpTaskVersionTx(tx *sql.Tx, id int64, version int64) error {
	res, err := tx.Exec(
		`UPDATE tasks SET version = version + 1, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND version = ?;`, id, version)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTaskUpdateFailed, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var cur int64
		_ = tx.QueryRow(`SELECT version FROM tasks WHERE id = ?;`, id).Scan(&cur)
		return fmt.Errorf("%w (current=%d)", ErrVersionConflict, cur)
	}
	return nil
}

// GetSubtaskStatusTx 在 tx 里取子任务 status + parentID + version。
// 顶层 task(parent_id 为空)返错误。
func (c *TaskStore) GetSubtaskStatusTx(tx *sql.Tx, id int64) (domain.SubtaskStatus, int64, int64, error) {
	var status string
	var parentID sql.NullInt64
	var ver int64
	err := tx.QueryRow(
		`SELECT status, parent_id, version FROM tasks WHERE id = ? AND parent_id IS NOT NULL;`, id,
	).Scan(&status, &parentID, &ver)
	if err != nil {
		return "", 0, 0, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
	}
	return domain.SubtaskStatus(status), parentID.Int64, ver, nil
}

// DeleteSubtaskTx 在 tx 里删子任务(parent_id 非空)。
func (c *TaskStore) DeleteSubtaskTx(tx *sql.Tx, id int64) error {
	_, err := tx.Exec(
		`DELETE FROM tasks WHERE id = ? AND parent_id IS NOT NULL;`, id)
	return err
}

// AppendSubtasksTx 是 AppendSubtasks 的事务变体。order_index 接现有最大值之后。
func (c *TaskStore) AppendSubtasksTx(tx *sql.Tx, taskID int64, subs []SubtaskInput) error {
	if len(subs) == 0 {
		return nil
	}
	var maxOrder int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(order_index), -1) FROM tasks WHERE parent_id = ?;`, taskID,
	).Scan(&maxOrder); err != nil {
		return err
	}
	for i, s := range subs {
		var due any
		if s.DueDate != nil {
			due = *s.DueDate
		}
		if _, err := tx.Exec(
			`INSERT INTO tasks (parent_id, title, estimated_minutes, due_date, order_index, source, status)
			 VALUES (?, ?, ?, ?, ?, 'manual', ?);`,
			taskID, s.Title, s.EstimatedMinutes, due, maxOrder+1+i,
			string(domain.SubtaskStatusActive),
		); err != nil {
			return err
		}
	}
	return nil
}

// AppendSubtasks 仅向 task 追加新子任务,不删除/不修改任何已有行。
// order_index 接在现有同 task 子任务最大值之后。
func (c *TaskStore) AppendSubtasks(taskID int64, subs []SubtaskInput) error {
	if len(subs) == 0 {
		return nil
	}
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var maxOrder int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(order_index), -1) FROM tasks WHERE parent_id = ?;`, taskID,
	).Scan(&maxOrder); err != nil {
		return err
	}

	for i, s := range subs {
		var due any
		if s.DueDate != nil {
			due = *s.DueDate
		}
		if _, err := tx.Exec(
			`INSERT INTO tasks (parent_id, title, estimated_minutes, due_date, order_index, source, status)
			 VALUES (?, ?, ?, ?, ?, 'manual', ?);`,
			taskID, s.Title, s.EstimatedMinutes, due, maxOrder+1+i,
			string(domain.SubtaskStatusActive),
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReplaceSubtasksKeepDone 删除 task 下所有非 done 子任务,再插入新集合;
// done 行原样保留。新条目 order_index 接在保留的 done 行之后。
func (c *TaskStore) ReplaceSubtasksKeepDone(taskID int64, subs []SubtaskInput) error {
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(
		`DELETE FROM tasks WHERE parent_id = ? AND status != 'done';`, taskID,
	); err != nil {
		return err
	}

	var maxOrder int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(order_index), -1) FROM tasks WHERE parent_id = ?;`, taskID,
	).Scan(&maxOrder); err != nil {
		return err
	}

	for i, s := range subs {
		var due any
		if s.DueDate != nil {
			due = *s.DueDate
		}
		if _, err := tx.Exec(
			`INSERT INTO tasks (parent_id, title, estimated_minutes, due_date, order_index, source, status)
			 VALUES (?, ?, ?, ?, ?, 'manual', ?);`,
			taskID, s.Title, s.EstimatedMinutes, due, maxOrder+1+i,
			string(domain.SubtaskStatusActive),
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SubtaskInput 是 AppendSubtasks / ReplaceSubtasks* 接受的子任务描述。
type SubtaskInput struct {
	Title            string
	EstimatedMinutes int
	DueDate          *string
}

// ----- 内部辅助 -----

const taskCols = `id, parent_id, title, notes, status, due_date,
	scheduled_start, scheduled_end, pinned, estimated_minutes, order_index,
	source, version, priority_score, urgency_score, energy_required,
	context_tag, blocked_by, project_id, completed_at, recurrence_rule,
	recurrence_count, recurrence_until, recurrence_series_id, created_at,
	updated_at`

const subtaskCols = `id, parent_id, title, estimated_minutes, order_index, status, version, created_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(row rowScanner) (*domain.TaskRow, error) {
	var t domain.TaskRow
	var parent sql.NullInt64
	var notes sql.NullString
	var status string
	var dueDate sql.NullString
	var schedStart, schedEnd sql.NullInt64
	var pinned int
	var blockedBy sql.NullString
	var projectID sql.NullInt64
	var completedAt sql.NullTime
	var recurrenceUntil sql.NullString
	var recurrenceSeriesID sql.NullInt64
	err := row.Scan(
		&t.ID, &parent, &t.Title, &notes, &status, &dueDate,
		&schedStart, &schedEnd, &pinned, &t.EstimatedMinutes, &t.OrderIndex,
		&t.Source, &t.Version, &t.PriorityScore, &t.UrgencyScore, &t.EnergyRequired,
		&t.ContextTag, &blockedBy, &projectID, &completedAt,
		&t.RecurrenceRule, &t.RecurrenceCount, &recurrenceUntil, &recurrenceSeriesID,
		&t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
	}
	if parent.Valid {
		v := parent.Int64
		t.ParentID = &v
	}
	if notes.Valid {
		t.Notes = notes.String
	}
	t.Status = domain.TaskStatus(status)
	if dueDate.Valid {
		v := dueDate.String
		t.DueDate = &v
	}
	if schedStart.Valid {
		v := schedStart.Int64
		t.ScheduledStart = &v
	}
	if schedEnd.Valid {
		v := schedEnd.Int64
		t.ScheduledEnd = &v
	}
	t.Pinned = pinned != 0
	if blockedBy.Valid {
		var ids []int64
		if jerr := json.Unmarshal([]byte(blockedBy.String), &ids); jerr == nil {
			t.BlockedBy = ids
		}
	}
	if projectID.Valid {
		v := projectID.Int64
		t.ProjectID = &v
	}
	if completedAt.Valid {
		v := completedAt.Time
		t.CompletedAt = &v
	}
	if recurrenceUntil.Valid {
		v := recurrenceUntil.String
		t.RecurrenceUntil = &v
	}
	if recurrenceSeriesID.Valid {
		v := recurrenceSeriesID.Int64
		t.RecurrenceSeriesID = &v
	}
	return &t, nil
}

func scanTaskRow(rows *sql.Rows) (*domain.TaskRow, error) { return scanTask(rows) }

func scanSubtaskRow(rows rowScanner) (domain.SubtaskRow, error) {
	var s domain.SubtaskRow
	var parent sql.NullInt64
	var status string
	if err := rows.Scan(
		&s.ID, &parent, &s.Title, &s.EstimatedMinutes, &s.OrderIndex,
		&status, &s.Version, &s.CreatedAt,
	); err != nil {
		return s, fmt.Errorf("%w: %v", ErrTaskQueryFailed, err)
	}
	if parent.Valid {
		s.TaskID = parent.Int64
	}
	s.Status = domain.SubtaskStatus(status)
	return s, nil
}

func joinComma(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ", "
		}
		out += p
	}
	return out
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
