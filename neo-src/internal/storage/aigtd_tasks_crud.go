// Package storage —— AITasksCrud:tasks 表 + 子任务(tasks.parent_id 关联)
// + ai_jobs 表的统一 CRUD。
//
// 设计要点：
//
//   - tasks 与 ai_jobs 是同一表簇,共享迁移与索引;
//   - 子任务通过 parent_id 关联到顶层 task(自引用树,非独立子表);
//   - ai_jobs.status 状态机由 worker 维护;本 CRUD 只负责持久化;
//   - 字段更新走指针语义(nil = 不动),避免零值覆盖;
package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"little-timer/internal/domain"
)

// AITaskError 是 AI GTD 任务/子任务/作业持久化层的错误哨兵。
type AITaskError string

const (
	ErrAITaskInsertFailed AITaskError = "ai task insert failed"
	ErrAITaskUpdateFailed AITaskError = "ai task update failed"
	ErrAITaskQueryFailed  AITaskError = "ai task query failed"
	ErrAITaskDeleteFailed AITaskError = "ai task delete failed"

	// ErrJobInFlight 表示该 task 已有 queued/running 的 ai_job,新入队被
	// ai_jobs 的部分 UNIQUE 索引拒绝(handler 转为 409 Conflict)。
	ErrJobInFlight AITaskError = "ai job in flight"

	// Error 让 AITaskError 实现 error 接口(与其他 sentinel 类型一致)。
	// (HabitError 用的是同构写法,详见 habit.go。)
)

func (e AITaskError) Error() string { return string(e) }

// ErrVersionConflict 标记乐观锁 WHERE id=? AND version=? 命中 0 行;
// 错误通过 fmt.Errorf("%w (current=%d)", ...) 包裹当前 server 端 version
// (便于客户端重新拉取并回写),handler 据此返 409 Conflict。
var ErrVersionConflict = errors.New("task version conflict")

// TaskUpdateFields 携带可选的更新字段。指针为 nil 表示不动;Clear* 标志
// 为 true 表示把对应列显式置 NULL(覆盖之前的值)。
type TaskUpdateFields struct {
	Title               *string
	RawText             *string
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
	UserEditedTitle     *bool
	// v11:5 维调度评分字段(见 scheduler 设计 §3.1)。nil = 不动。
	PriorityScore  *int
	UrgencyScore   *int
	EnergyRequired *int
	ContextTag     *string
	// BlockedBy / ClearBlockedBy: blocked_by 列是 JSON 数组;Pointer 设置
	// 时把切片 marshal 为 JSON 写入;ClearBlockedBy=true 显式重置为 '[]'。
	BlockedBy      *[]int64
	ClearBlockedBy bool
}

// SubtaskUpdateFields 是子任务的更新字段集合。
type SubtaskUpdateFields struct {
	Title            *string
	Status           *domain.SubtaskStatus
	EstimatedMinutes *int64
	OrderIndex       *int64
}

// AITasksCrud 操作 tasks 表与 ai_jobs 表。
type AITasksCrud struct {
	db *sql.DB
}

// NewAITasksCrud 返回空的 AITasksCrud。SetDB 由 SqliteManager 调用。
func NewAITasksCrud() *AITasksCrud { return &AITasksCrud{} }

// SetDB 接入 *sql.DB。
func (c *AITasksCrud) SetDB(db *sql.DB) { c.db = db }

// CreateTask 建一条顶层 task(raw_text 入库,其余列取默认值)。
func (c *AITasksCrud) CreateTask(rawText, source string) (int64, error) {
	res, err := c.db.Exec(
		`INSERT INTO tasks (raw_text, source, status, ai_status) VALUES (?, ?, 'inbox', 'pending');`,
		rawText, source,
	)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrAITaskInsertFailed, err)
	}
	return res.LastInsertId()
}

// GetTask 按 ID 取一行任务 + 它的全部子任务(按 order_index, id 排序)。
func (c *AITasksCrud) GetTask(id int64) (*domain.TaskRow, []domain.SubtaskRow, error) {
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
// `status` 为空表示不过滤;默认隐藏 archived/rejected。
func (c *AITasksCrud) ListTopLevel(status string, limit, offset int) ([]domain.TaskRow, error) {
	return c.ListTasks(status, nil, limit, offset)
}

// ListTasks 列出任务。parentID 为 nil 时相当于 ListTopLevel(顶层);
// 非 nil 时过滤到指定父任务的直接子任务。`status` 为空表示不过滤;
// 顶层默认隐藏 archived/rejected。
func (c *AITasksCrud) ListTasks(status string, parentID *int64, limit, offset int) ([]domain.TaskRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + taskCols + ` FROM tasks WHERE `
	args := []any{}
	if parentID != nil {
		q += `parent_id = ?`
		args = append(args, *parentID)
	} else {
		q += `parent_id IS NULL`
	}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	} else if parentID == nil {
		q += ` AND status NOT IN ('archived','rejected')`
	}
	q += ` ORDER BY created_at DESC LIMIT ? OFFSET ?;`
	args = append(args, limit, offset)

	rows, err := c.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAITaskQueryFailed, err)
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
func (c *AITasksCrud) ListSubtasks(taskID int64) ([]domain.SubtaskRow, error) {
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
func (c *AITasksCrud) ListSubtasksBatch(parentIDs []int64) (map[int64][]domain.SubtaskRow, error) {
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
			return nil, fmt.Errorf("%w: %v", ErrAITaskQueryFailed, err)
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
			return nil, fmt.Errorf("%w: %v", ErrAITaskQueryFailed, err)
		}
	}
	return out, nil
}

// GetTaskVersion 返回某 task 当前的乐观锁 version(读 tasks.version 单列)。
// 供 worker / 内部 helper 在写之前取当前 server 版本。sql.ErrNoRows 在 task
// 不存在时返回(由 caller 决定如何处理)。
func (c *AITasksCrud) GetTaskVersion(id int64) (int64, error) {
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
func (c *AITasksCrud) updateWithVersion(exec dbExecer, id int64, fields TaskUpdateFields, version int64) error {
	sets, args := buildTaskUpdateSets(fields)
	if len(sets) == 0 {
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
		return fmt.Errorf("%w: %v", ErrAITaskUpdateFailed, err)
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
// 调用前 caller 必须取到当前 server 端 version(handler 通过
// middleware.GetVersion(c) 拿到,worker / 内部 helper 通过 GetTaskVersion
// 取);落库后 version 自增;0 行受影响 → ErrVersionConflict + 当前 version。
func (c *AITasksCrud) UpdateTask(id int64, fields TaskUpdateFields, version int64) error {
	return c.updateWithVersion(c.db, id, fields, version)
}

// UpdateTaskTx 是 UpdateTask 的事务变体,语义完全一致 —— 共享 updateWithVersion
// 中心函数,无 SQL 分叉。供 Task 6 在 scheduler 事务里调用。
func (c *AITasksCrud) UpdateTaskTx(tx *sql.Tx, id int64, fields TaskUpdateFields, version int64) error {
	return c.updateWithVersion(tx, id, fields, version)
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
	if fields.RawText != nil {
		add("raw_text", *fields.RawText)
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
	if fields.UserEditedTitle != nil {
		add("user_edited_title", boolToInt(*fields.UserEditedTitle))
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
	return sets, args
}

// SetAIStatus 只更新 ai_status / ai_error / updated_at。
func (c *AITasksCrud) SetAIStatus(taskID int64, status domain.AIStatus, errMsg string) error {
	_, err := c.db.Exec(
		`UPDATE tasks SET ai_status = ?, ai_error = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?;`,
		string(status), errMsg, taskID,
	)
	return err
}

// setAIStatusTx 是 SetAIStatus 的事务变体(供 EnqueueReparse 复用),SQL 与
// 语义完全一致,仅把执行器从 *sql.DB 换成 *sql.Tx。
func (c *AITasksCrud) setAIStatusTx(tx *sql.Tx, taskID int64, status domain.AIStatus, errMsg string) error {
	_, err := tx.Exec(
		`UPDATE tasks SET ai_status = ?, ai_error = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?;`,
		string(status), errMsg, taskID,
	)
	return err
}

// SetTaskStatus 更新 status 与 updated_at。
func (c *AITasksCrud) SetTaskStatus(id int64, status domain.TaskStatus) error {
	_, err := c.db.Exec(
		`UPDATE tasks SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?;`,
		string(status), id,
	)
	return err
}

// DeleteTask 删除一条任务(级联到子任务与 ai_jobs),带乐观锁。
//
// `version` 为调用方期望的 server 端版本(handler 通过 middleware.GetVersion
// 拿,内部 rollback 通过 GetTaskVersion 取)。0 行受影响 → ErrVersionConflict
// 并附当前 server 版本(handler 据此返 409,UI 据此提示用户刷新)。
//
// `version < 0` 是非法值 —— ConflictGuard 已保证请求层 >= 0。
func (c *AITasksCrud) DeleteTask(id int64, version int64) error {
	res, err := c.db.Exec(
		`DELETE FROM tasks WHERE id = ? AND version = ?;`,
		id, version,
	)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAITaskDeleteFailed, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		cur, _ := c.GetTaskVersion(id)
		return fmt.Errorf("%w (current=%d)", ErrVersionConflict, cur)
	}
	return nil
}

// MarkParsedAt 设置 parsed_at。
func (c *AITasksCrud) MarkParsedAt(taskID int64) error {
	_, err := c.db.Exec(
		`UPDATE tasks SET parsed_at = CURRENT_TIMESTAMP WHERE id = ?;`, taskID,
	)
	return err
}

// CreateSubtask 建一条子任务(parent_id 指向顶层 task)。
func (c *AITasksCrud) CreateSubtask(taskID int64, title string, estMin int, dueDate *string, orderIndex int) (int64, error) {
	var due any
	if dueDate != nil {
		due = *dueDate
	}
	res, err := c.db.Exec(
		`INSERT INTO tasks (parent_id, title, estimated_minutes, due_date, order_index, source, status, ai_status)
		 VALUES (?, ?, ?, ?, ?, 'ai', 'active', 'done');`,
		taskID, title, estMin, due, orderIndex,
	)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrAITaskInsertFailed, err)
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
func (c *AITasksCrud) updateSubtaskWithVersion(exec dbExecer, id int64, fields SubtaskUpdateFields, version int64) error {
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
		return fmt.Errorf("%w: %v", ErrAITaskUpdateFailed, err)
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
// 调用前 caller 必须取到当前 server 端 version(handler 通过
// middleware.GetVersion(c),内部 helper 通过 GetTaskVersion),落库后 version
// 自增;0 行受影响 → ErrVersionConflict + 当前 version。
func (c *AITasksCrud) UpdateSubtask(id int64, fields SubtaskUpdateFields, version int64) error {
	return c.updateSubtaskWithVersion(c.db, id, fields, version)
}

// UpdateSubtaskTx 是 UpdateSubtask 的事务变体,语义完全一致 —— 共享
// updateSubtaskWithVersion 中心函数,无 SQL 分叉。供未来在事务里批量
// 更新子任务的调用方使用(目前未引用,作为对称 API 暴露)。
func (c *AITasksCrud) UpdateSubtaskTx(tx *sql.Tx, id int64, fields SubtaskUpdateFields, version int64) error {
	return c.updateSubtaskWithVersion(tx, id, fields, version)
}

// DeleteSubtask 删除一条子任务(必须 parent_id 非空,误删顶层有 FK 兜底)。
func (c *AITasksCrud) DeleteSubtask(id int64) error {
	_, err := c.db.Exec(`DELETE FROM tasks WHERE id = ? AND parent_id IS NOT NULL;`, id)
	return err
}

// HasInFlightJob 返回某 task 是否有 ai_jobs 行处于 queued/running 状态。
// reparse 等端点用它阻止重复入队。
func (c *AITasksCrud) HasInFlightJob(taskID int64) (bool, error) {
	var n int
	err := c.db.QueryRow(
		`SELECT COUNT(*) FROM ai_jobs WHERE task_id = ? AND status IN ('queued', 'running');`,
		taskID,
	).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// BumpTaskVersionTx 在 tx 里原子地把 task version 自增 +1(乐观锁闸门)。
//   - 0 行受影响 → ErrVersionConflict 并附带当前 server 端 version(handler 据此返 409);
//   - adopt 事务里用作纯子任务改动 / no_op 的版本闸门(改 action 不走此路径,
//     走 UpdateTaskTx 自带的 CAS + bump,避免双 bump)。
func (c *AITasksCrud) BumpTaskVersionTx(tx *sql.Tx, id int64, version int64) error {
	res, err := tx.Exec(
		`UPDATE tasks SET version = version + 1, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND version = ?;`, id, version)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAITaskUpdateFailed, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var cur int64
		_ = tx.QueryRow(`SELECT version FROM tasks WHERE id = ?;`, id).Scan(&cur)
		return fmt.Errorf("%w (current=%d)", ErrVersionConflict, cur)
	}
	return nil
}

// GetSubtaskStatusTx 在 tx 里取子任务 status + parentID + version(供
// applySubChangesTx 决定是否跳过 + 跨 task 校验)。顶层 task(parent_id 为空)
// 返错误。parentID 用于 adopt handler 校验"子任务属于本 task",防止跨 task
// 误改子任务(Review Fix I-3:子任务必须属于 body.Proposal.TaskID)。
func (c *AITasksCrud) GetSubtaskStatusTx(tx *sql.Tx, id int64) (domain.SubtaskStatus, int64, int64, error) {
	var status string
	var parentID sql.NullInt64
	var ver int64
	err := tx.QueryRow(
		`SELECT status, parent_id, version FROM tasks WHERE id = ? AND parent_id IS NOT NULL;`, id,
	).Scan(&status, &parentID, &ver)
	if err != nil {
		return "", 0, 0, fmt.Errorf("%w: %v", ErrAITaskQueryFailed, err)
	}
	return domain.SubtaskStatus(status), parentID.Int64, ver, nil
}

// DeleteSubtaskTx 在 tx 里删子任务(parent_id 非空)。
func (c *AITasksCrud) DeleteSubtaskTx(tx *sql.Tx, id int64) error {
	_, err := tx.Exec(
		`DELETE FROM tasks WHERE id = ? AND parent_id IS NOT NULL;`, id)
	return err
}

// AppendSubtasksTx 是 AppendSubtasks 的事务变体。order_index 接现有最大值之后;
// 与 adopt handler 共处一个事务,保证 ops + bump + adoption 插入原子。
func (c *AITasksCrud) AppendSubtasksTx(tx *sql.Tx, taskID int64, subs []SubtaskInput) error {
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
			`INSERT INTO tasks (parent_id, title, estimated_minutes, due_date, order_index, source, status, ai_status)
			 VALUES (?, ?, ?, ?, ?, 'ai', ?, 'done');`,
			taskID, s.Title, s.EstimatedMinutes, due, maxOrder+1+i,
			string(domain.SubtaskStatusActive),
		); err != nil {
			return err
		}
	}
	return nil
}

// AppendSubtasks 仅向 task 追加新子任务,不删除/不修改任何已有行。
// order_index 接在现有同 task 子任务最大值之后。不做 title 去重
// (spec §3.3 / Q2:LLM 偶发重复由 UI 处理,worker 端不主动去重)。
func (c *AITasksCrud) AppendSubtasks(taskID int64, subs []SubtaskInput) error {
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
			`INSERT INTO tasks (parent_id, title, estimated_minutes, due_date, order_index, source, status, ai_status)
			 VALUES (?, ?, ?, ?, ?, 'ai', ?, 'done');`,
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
// reparse mode='replace' 时使用。
func (c *AITasksCrud) ReplaceSubtasksKeepDone(taskID int64, subs []SubtaskInput) error {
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
			`INSERT INTO tasks (parent_id, title, estimated_minutes, due_date, order_index, source, status, ai_status)
			 VALUES (?, ?, ?, ?, ?, 'ai', ?, 'done');`,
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

// EnqueueJob 入队一个 ai_jobs 行(状态 queued)。mode 为空时按 append 处理。
// 同一 task 已有 queued/running job 时返回 ErrJobInFlight(部分 UNIQUE 索引)。
func (c *AITasksCrud) EnqueueJob(taskID int64, provider, model, reqPayload string, mode domain.AIJobMode) (int64, error) {
	if mode == "" {
		mode = domain.AIJobModeAppend
	}
	res, err := c.db.Exec(
		`INSERT INTO ai_jobs (task_id, provider, model, status, request_payload, mode)
		 VALUES (?, ?, ?, 'queued', ?, ?);`,
		taskID, provider, model, reqPayload, string(mode),
	)
	if err != nil {
		if isUniqueViolation(err) {
			return 0, ErrJobInFlight
		}
		return 0, fmt.Errorf("%w: %v", ErrAITaskInsertFailed, err)
	}
	return res.LastInsertId()
}

// readRawTextTx 在事务内读取 task 当前 raw_text(不存在 → 空串)。
// EnqueueReparse 用它做"写后读",保证 request_payload 等于本事务落库的
// raw_text。
func (c *AITasksCrud) readRawTextTx(tx *sql.Tx, taskID int64) (string, error) {
	var raw string
	err := tx.QueryRow(`SELECT COALESCE(raw_text, '') FROM tasks WHERE id = ?;`, taskID).Scan(&raw)
	return raw, err
}

// EnqueueReparse 是 reparse 的原子入口:
//   - rawUpdate 非空: 用 version 乐观锁改写 raw_text(0 行影响 → ErrVersionConflict)
//   - 总是: ai_status 置为 pending, ai_error 清空
//   - 总是: 入队一条 queued ai_job(同 task 已有 queued/running → ErrJobInFlight)
//
// 三步在同一个 *sql.Tx 内,任一失败 → 整段 rollback(loser 零残留:
// raw_text / ai_status / ai_jobs 行数都像没发生过这次 reparse)。
// request_payload 取事务内写后读的 raw_text。
//
// rawUpdate==nil 时 version 入参被忽略(无乐观锁需要)。
func (c *AITasksCrud) EnqueueReparse(
	taskID int64,
	rawUpdate *TaskUpdateFields,
	version int64,
	provider, model string,
	mode domain.AIJobMode,
) (int64, error) {
	if mode == "" {
		mode = domain.AIJobModeAppend
	}
	tx, err := c.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }() // 已 Commit 后 Rollback 是 no-op

	if rawUpdate != nil {
		if err := c.updateWithVersion(tx, taskID, *rawUpdate, version); err != nil {
			return 0, err
		}
	}
	if err := c.setAIStatusTx(tx, taskID, domain.AIStatusPending, ""); err != nil {
		return 0, err
	}
	payload, err := c.readRawTextTx(tx, taskID)
	if err != nil {
		return 0, err
	}
	res, err := tx.Exec(
		`INSERT INTO ai_jobs (task_id, provider, model, status, request_payload, mode)
		 VALUES (?, ?, ?, 'queued', ?, ?);`,
		taskID, provider, model, payload, string(mode),
	)
	if err != nil {
		if isUniqueViolation(err) {
			return 0, ErrJobInFlight
		}
		return 0, fmt.Errorf("%w: %v", ErrAITaskInsertFailed, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// isUniqueViolation 判定 error 是否来自 SQLite UNIQUE 约束。
// 部分 UNIQUE 索引(idx_ai_jobs_in_flight)冲突时,INSERT 会报
// "UNIQUE constraint failed";不同驱动暴露的码不同,故做双重判定。
func isUniqueViolation(err error) bool {
	var coder interface{ Code() int }
	if errors.As(err, &coder) {
		code := coder.Code()
		// 19 = SQLITE_CONSTRAINT;2067 = SQLITE_CONSTRAINT_UNIQUE(扩展码)
		if code == 19 || code == 2067 || code&0xff == 19 {
			return true
		}
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// ClaimNextQueuedJob 原子地取出最早一个 queued 任务,标记为 running。
// 用 SQLite 的 UPDATE...RETURNING(3.35+) 单条 SQL 实现。attempts 不在此处
// 自增 —— 重试语义由 worker 在 RequeueJob 里增加,避免"claim = 一次尝试"的双计。
func (c *AITasksCrud) ClaimNextQueuedJob() (*domain.AIJobRow, error) {
	row := c.db.QueryRow(
		`UPDATE ai_jobs
		 SET status = 'running', started_at = CURRENT_TIMESTAMP
		 WHERE id = (
		   SELECT id FROM ai_jobs WHERE status = 'queued'
		   ORDER BY created_at ASC LIMIT 1
		 )
		 RETURNING ` + aiJobCols + `;`,
	)
	return scanAIJobRow(row)
}

// PeekNextQueuedJob 只读地查下一个待处理 job,不做任何写入。空队列返回
// (nil, nil)。
func (c *AITasksCrud) PeekNextQueuedJob() (*domain.AIJobRow, error) {
	row := c.db.QueryRow(
		`SELECT ` + aiJobCols + ` FROM ai_jobs WHERE status = 'queued' ORDER BY created_at ASC LIMIT 1;`)
	job, err := scanAIJobRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return job, nil
}

// RequeueJob 把 running 的 job 退回 queued,attempts 自增,started_at 清空。
// 供 Worker 在遇到可重试错误(ErrRetryable)且未达上限时调用。
func (c *AITasksCrud) RequeueJob(jobID int64) error {
	_, err := c.db.Exec(
		`UPDATE ai_jobs
		 SET status='queued', started_at=NULL, attempts=attempts+1
		 WHERE id=? AND status='running';`,
		jobID,
	)
	return err
}

// MarkJobRunning 显式标记 running(当前实现由 ClaimNextQueuedJob 自动置位,
// 保留给其他调用方)。
func (c *AITasksCrud) MarkJobRunning(jobID int64) error {
	_, err := c.db.Exec(
		`UPDATE ai_jobs SET status='running', started_at=CURRENT_TIMESTAMP WHERE id=?;`, jobID,
	)
	return err
}

// MarkJobSuccess 写入响应 + 终态。
func (c *AITasksCrud) MarkJobSuccess(jobID int64, respPayload string, inTok, outTok int) error {
	_, err := c.db.Exec(
		`UPDATE ai_jobs
		 SET status='success', finished_at=CURRENT_TIMESTAMP,
		     response_payload=?, input_tokens=?, output_tokens=?
		 WHERE id=?;`,
		respPayload, inTok, outTok, jobID,
	)
	return err
}

// MarkJobFailed 写入失败原因 + 终态。可选 audit 字段(respText/inTok/outTok)
// 即使解析失败也保留最后一次 LLM 响应,便于排查。
func (c *AITasksCrud) MarkJobFailed(jobID int64, errMsg, respText string, inTok, outTok int) error {
	_, err := c.db.Exec(
		`UPDATE ai_jobs SET status='failed', finished_at=CURRENT_TIMESTAMP,
		    error_message=?, response_payload=?, input_tokens=?, output_tokens=?
		 WHERE id=?;`,
		errMsg, respText, inTok, outTok, jobID,
	)
	return err
}

// ReclaimStuckRunningJobs 把超过 thresholdSeconds 秒还卡在 running 的 job
// 退回 queued,attempts 自增(started_at 也清空)。attempts 累加与 RequeueJob
// 共用同一上限(maxJobAttempts,见 worker.go),防止 worker panic/OOM 后
// 一直 reclaim 绕开重试上限。
func (c *AITasksCrud) ReclaimStuckRunningJobs(thresholdSeconds int) (int, error) {
	res, err := c.db.Exec(
		fmt.Sprintf(
			`UPDATE ai_jobs
			 SET status='queued', started_at=NULL, attempts=attempts+1
			 WHERE status='running' AND started_at < datetime('now', '-%d seconds');`,
			thresholdSeconds,
		),
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// LatestJobForTask 返回某 task 的最近一条 ai_job(按 id DESC)。
func (c *AITasksCrud) LatestJobForTask(taskID int64) (*domain.AIJobRow, error) {
	row := c.db.QueryRow(
		`SELECT `+aiJobCols+` FROM ai_jobs WHERE task_id = ? ORDER BY id DESC LIMIT 1;`,
		taskID,
	)
	return scanAIJobRow(row)
}

// ----- 内部辅助 -----

const taskCols = `id, parent_id, raw_text, title, notes, status, due_date,
	scheduled_start, scheduled_end, pinned, estimated_minutes, order_index,
	source, ai_status, ai_error, user_edited_title, version, priority_score,
	urgency_score, energy_required, context_tag, blocked_by, created_at,
	updated_at, parsed_at`

const subtaskCols = `id, parent_id, title, estimated_minutes, order_index, status, version, created_at`

const aiJobCols = `id, task_id, provider, model, status, request_payload,
	response_payload, error_message, input_tokens, output_tokens, attempts,
	mode, started_at, finished_at, created_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(row rowScanner) (*domain.TaskRow, error) {
	var t domain.TaskRow
	var parent sql.NullInt64
	var rawText, notes sql.NullString
	var status string
	var dueDate sql.NullString
	var schedStart, schedEnd sql.NullInt64
	var pinned, userEditedTitle int
	var aiStatus, aiError sql.NullString
	var parsedAt sql.NullTime
	// v11:乐观锁 + 5 维评分列。blocked_by 是 JSON 文本(CHECK json_valid)。
	var blockedBy sql.NullString
	err := row.Scan(
		&t.ID, &parent, &rawText, &t.Title, &notes, &status, &dueDate,
		&schedStart, &schedEnd, &pinned, &t.EstimatedMinutes, &t.OrderIndex,
		&t.Source, &aiStatus, &aiError, &userEditedTitle,
		&t.Version, &t.PriorityScore, &t.UrgencyScore, &t.EnergyRequired,
		&t.ContextTag, &blockedBy,
		&t.CreatedAt, &t.UpdatedAt, &parsedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAITaskQueryFailed, err)
	}
	if parent.Valid {
		v := parent.Int64
		t.ParentID = &v
	}
	if rawText.Valid {
		t.RawText = rawText.String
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
	t.UserEditedTitle = userEditedTitle != 0
	t.AIStatus = domain.AIStatus(aiStatus.String)
	if aiError.Valid {
		t.AIError = aiError.String
	}
	if blockedBy.Valid {
		var ids []int64
		if jerr := json.Unmarshal([]byte(blockedBy.String), &ids); jerr == nil {
			t.BlockedBy = ids
		}
	}
	if parsedAt.Valid {
		v := parsedAt.Time
		t.ParsedAt = &v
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
		return s, fmt.Errorf("%w: %v", ErrAITaskQueryFailed, err)
	}
	if parent.Valid {
		s.TaskID = parent.Int64
	}
	s.Status = domain.SubtaskStatus(status)
	return s, nil
}

func scanAIJobRow(row rowScanner) (*domain.AIJobRow, error) {
	var j domain.AIJobRow
	var status, mode string
	var resp, errMsg sql.NullString
	var inTok, outTok sql.NullInt64
	var started, finished sql.NullTime
	if err := row.Scan(
		&j.ID, &j.TaskID, &j.Provider, &j.Model, &status,
		&j.RequestPayload, &resp, &errMsg, &inTok, &outTok, &j.Attempts,
		&mode,
		&started, &finished, &j.CreatedAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrAITaskQueryFailed, err)
	}
	j.Status = domain.AIJobStatus(status)
	j.Mode = domain.AIJobMode(mode)
	if resp.Valid {
		j.ResponsePayload = resp.String
	}
	if errMsg.Valid {
		j.ErrorMessage = errMsg.String
	}
	if inTok.Valid {
		v := int(inTok.Int64)
		j.InputTokens = &v
	}
	if outTok.Valid {
		v := int(outTok.Int64)
		j.OutputTokens = &v
	}
	if started.Valid {
		v := started.Time
		j.StartedAt = &v
	}
	if finished.Valid {
		v := finished.Time
		j.FinishedAt = &v
	}
	return &j, nil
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
