// Package stats 提供待办与专注统计的只读聚合查询。
//
// 所有函数只读、无写副作用，SQL 全部参数化。日期边界按调用方传入的
// 时区计算；任务表里的 created_at / completed_at 以 UTC 存储，范围过滤
// 使用 UTC 文本边界以命中 created_at / completed_at 索引。
package stats

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"
)

// ErrInvalidGroupBy 表示 focus 统计的 group_by 不是 task|project|day。
var ErrInvalidGroupBy = errors.New("invalid group_by")

// DayCount 是某一天（按用户时区）的任务完成数量。
type DayCount struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

// ProjectCount 是项目维度的完成与未完成数量。
type ProjectCount struct {
	ProjectID int64  `json:"project_id"`
	Name      string `json:"name"`
	Completed int    `json:"completed"`
	Open      int    `json:"open"`
}

// TagCount 是标签维度的完成与未完成数量。
type TagCount struct {
	TagID     int64  `json:"tag_id"`
	Name      string `json:"name"`
	Completed int    `json:"completed"`
	Open      int    `json:"open"`
}

// TaskStats 是待办统计结果。
type TaskStats struct {
	Created         int            `json:"created"`
	Completed       int            `json:"completed"`
	OverdueOpen     int            `json:"overdue_open"`
	CompletionByDay []DayCount     `json:"completion_by_day"`
	ByProject       []ProjectCount `json:"by_project"`
	ByTag           []TagCount     `json:"by_tag"`
}

// FocusEntry 是专注统计的一个分组项。Key 对 task/project 为数字 ID，
// 对 day 为 YYYY-MM-DD；无关联任务/项目的会话归入 key="unassigned"。
type FocusEntry struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Seconds int64  `json:"seconds"`
}

// FocusStats 是专注统计结果。
type FocusStats struct {
	TotalSeconds int64        `json:"total_seconds"`
	Entries      []FocusEntry `json:"entries"`
}

// QueryTaskStats 在 [from, to) 范围内聚合待办统计。
//
// 口径：
//   - created：created_at 落在 [from,to) 的任务数；
//   - completed：completed_at 落在 [from,to) 的任务数；
//   - overdue_open：当前未完成（status NOT IN ('done','archived')）且
//     due_date < today(tz) 的任务数；
//   - completion_by_day：completed_at 落在范围的任务按 tz 日期分组计数；
//   - by_project / by_tag：completed 为范围内完成数，open 为当前未完成数
//     （不含 done/archived），仅返回至少有一项计数大于 0 的项目/标签。
func QueryTaskStats(db *sql.DB, from, to time.Time, tz *time.Location) (TaskStats, error) {
	out := TaskStats{
		CompletionByDay: []DayCount{},
		ByProject:       []ProjectCount{},
		ByTag:           []TagCount{},
	}
	if tz == nil {
		tz = time.UTC
	}
	if !from.Before(to) {
		return out, nil
	}
	fromBound := sqliteTimeBound(from)
	toBound := sqliteTimeBound(to)

	if err := db.QueryRow(
		`SELECT COUNT(*) FROM tasks WHERE created_at >= ? AND created_at < ?;`,
		fromBound, toBound,
	).Scan(&out.Created); err != nil {
		return out, fmt.Errorf("stats: count created: %w", err)
	}

	if err := db.QueryRow(
		`SELECT COUNT(*) FROM tasks WHERE completed_at >= ? AND completed_at < ?;`,
		fromBound, toBound,
	).Scan(&out.Completed); err != nil {
		return out, fmt.Errorf("stats: count completed: %w", err)
	}

	today := time.Now().In(tz).Format("2006-01-02")
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM tasks
		 WHERE status NOT IN ('done','archived')
		   AND due_date IS NOT NULL AND due_date <> '' AND due_date < ?;`,
		today,
	).Scan(&out.OverdueOpen); err != nil {
		return out, fmt.Errorf("stats: count overdue_open: %w", err)
	}

	if err := queryCompletionByDay(db, fromBound, toBound, tz, &out); err != nil {
		return out, err
	}

	projectRows, err := db.Query(
		`SELECT p.id, p.name,
		        SUM(CASE WHEN t.completed_at IS NOT NULL AND t.completed_at >= ? AND t.completed_at < ? THEN 1 ELSE 0 END) AS completed,
		        SUM(CASE WHEN t.status NOT IN ('done','archived') THEN 1 ELSE 0 END) AS open
		 FROM projects p
		 JOIN tasks t ON t.project_id = p.id
		 GROUP BY p.id, p.name
		 HAVING completed > 0 OR open > 0
		 ORDER BY p.id;`,
		fromBound, toBound,
	)
	if err != nil {
		return out, fmt.Errorf("stats: by_project: %w", err)
	}
	defer projectRows.Close()
	for projectRows.Next() {
		var n ProjectCount
		if err := projectRows.Scan(&n.ProjectID, &n.Name, &n.Completed, &n.Open); err != nil {
			return out, fmt.Errorf("stats: scan by_project: %w", err)
		}
		out.ByProject = append(out.ByProject, n)
	}
	if err := projectRows.Err(); err != nil {
		return out, fmt.Errorf("stats: iterate by_project: %w", err)
	}

	tagRows, err := db.Query(
		`SELECT g.id, g.name,
		        SUM(CASE WHEN t.completed_at IS NOT NULL AND t.completed_at >= ? AND t.completed_at < ? THEN 1 ELSE 0 END) AS completed,
		        SUM(CASE WHEN t.status NOT IN ('done','archived') THEN 1 ELSE 0 END) AS open
		 FROM tags g
		 JOIN task_tags tt ON tt.tag_id = g.id
		 JOIN tasks t ON t.id = tt.task_id
		 GROUP BY g.id, g.name
		 HAVING completed > 0 OR open > 0
		 ORDER BY g.id;`,
		fromBound, toBound,
	)
	if err != nil {
		return out, fmt.Errorf("stats: by_tag: %w", err)
	}
	defer tagRows.Close()
	for tagRows.Next() {
		var n TagCount
		if err := tagRows.Scan(&n.TagID, &n.Name, &n.Completed, &n.Open); err != nil {
			return out, fmt.Errorf("stats: scan by_tag: %w", err)
		}
		out.ByTag = append(out.ByTag, n)
	}
	if err := tagRows.Err(); err != nil {
		return out, fmt.Errorf("stats: iterate by_tag: %w", err)
	}

	return out, nil
}

func queryCompletionByDay(db *sql.DB, fromBound, toBound string, tz *time.Location, out *TaskStats) error {
	rows, err := db.Query(
		`SELECT completed_at FROM tasks WHERE completed_at >= ? AND completed_at < ?;`,
		fromBound, toBound,
	)
	if err != nil {
		return fmt.Errorf("stats: completion_by_day: %w", err)
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return fmt.Errorf("stats: scan completion_by_day: %w", err)
		}
		ts, err := parseSQLTime(raw)
		if err != nil {
			return fmt.Errorf("stats: parse completed_at: %w", err)
		}
		counts[ts.In(tz).Format("2006-01-02")]++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("stats: iterate completion_by_day: %w", err)
	}
	days := make([]string, 0, len(counts))
	for d := range counts {
		days = append(days, d)
	}
	sort.Strings(days)
	out.CompletionByDay = make([]DayCount, 0, len(days))
	for _, d := range days {
		out.CompletionByDay = append(out.CompletionByDay, DayCount{Date: d, Count: counts[d]})
	}
	return nil
}

// QueryFocusStats 聚合 [from, to) 内已结束的 timer_sessions。
//
// groupBy 取值 task|project|day：
//   - task：按 task_id 分组，label 为任务标题；无任务归入 "unassigned"；
//   - project：经 tasks.project_id 归并，label 为项目名；无任务或无项目
//     归入 "unassigned"；
//   - day：按 from.Location() 时区的 YYYY-MM-DD 分组（key 与 label 均为
//     日期）。handler 传入的 from 携带 settings 时区。
//
// day 分组按 key 升序；task/project 按秒数降序、key 升序。
func QueryFocusStats(db *sql.DB, from, to time.Time, groupBy string) (FocusStats, error) {
	out := FocusStats{Entries: []FocusEntry{}}
	switch groupBy {
	case "task", "project", "day":
	default:
		return out, fmt.Errorf("%w: %q", ErrInvalidGroupBy, groupBy)
	}
	if !from.Before(to) {
		return out, nil
	}
	fromUnix := from.Unix()
	toUnix := to.Unix()

	if err := db.QueryRow(
		`SELECT COALESCE(SUM(elapsed_seconds), 0) FROM timer_sessions
		 WHERE is_finished = 1 AND started_at >= ? AND started_at < ?;`,
		fromUnix, toUnix,
	).Scan(&out.TotalSeconds); err != nil {
		return out, fmt.Errorf("stats: focus total: %w", err)
	}

	acc := map[string]FocusEntry{}
	add := func(key, label string, seconds int64) {
		e, ok := acc[key]
		if !ok {
			e = FocusEntry{Key: key, Label: label}
		}
		e.Seconds += seconds
		acc[key] = e
	}

	switch groupBy {
	case "task":
		rows, err := db.Query(
			`SELECT ts.task_id, t.title, COALESCE(SUM(ts.elapsed_seconds), 0)
			 FROM timer_sessions ts
			 LEFT JOIN tasks t ON t.id = ts.task_id
			 WHERE ts.is_finished = 1 AND ts.started_at >= ? AND ts.started_at < ?
			 GROUP BY ts.task_id, t.title;`,
			fromUnix, toUnix,
		)
		if err != nil {
			return out, fmt.Errorf("stats: focus by task: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var taskID sql.NullInt64
			var title sql.NullString
			var seconds int64
			if err := rows.Scan(&taskID, &title, &seconds); err != nil {
				return out, fmt.Errorf("stats: scan focus task: %w", err)
			}
			if taskID.Valid && title.Valid {
				add(strconv.FormatInt(taskID.Int64, 10), title.String, seconds)
			} else {
				add("unassigned", "unassigned", seconds)
			}
		}
		if err := rows.Err(); err != nil {
			return out, fmt.Errorf("stats: iterate focus task: %w", err)
		}
	case "project":
		rows, err := db.Query(
			`SELECT t.project_id, p.name, COALESCE(SUM(ts.elapsed_seconds), 0)
			 FROM timer_sessions ts
			 LEFT JOIN tasks t ON t.id = ts.task_id
			 LEFT JOIN projects p ON p.id = t.project_id
			 WHERE ts.is_finished = 1 AND ts.started_at >= ? AND ts.started_at < ?
			 GROUP BY t.project_id, p.name;`,
			fromUnix, toUnix,
		)
		if err != nil {
			return out, fmt.Errorf("stats: focus by project: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var projectID sql.NullInt64
			var name sql.NullString
			var seconds int64
			if err := rows.Scan(&projectID, &name, &seconds); err != nil {
				return out, fmt.Errorf("stats: scan focus project: %w", err)
			}
			if projectID.Valid && name.Valid {
				add(strconv.FormatInt(projectID.Int64, 10), name.String, seconds)
			} else {
				add("unassigned", "unassigned", seconds)
			}
		}
		if err := rows.Err(); err != nil {
			return out, fmt.Errorf("stats: iterate focus project: %w", err)
		}
	case "day":
		loc := from.Location()
		if loc == nil {
			loc = time.Local
		}
		rows, err := db.Query(
			`SELECT started_at, elapsed_seconds FROM timer_sessions
			 WHERE is_finished = 1 AND started_at >= ? AND started_at < ?;`,
			fromUnix, toUnix,
		)
		if err != nil {
			return out, fmt.Errorf("stats: focus by day: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var startedAt, seconds int64
			if err := rows.Scan(&startedAt, &seconds); err != nil {
				return out, fmt.Errorf("stats: scan focus day: %w", err)
			}
			day := time.Unix(startedAt, 0).In(loc).Format("2006-01-02")
			add(day, day, seconds)
		}
		if err := rows.Err(); err != nil {
			return out, fmt.Errorf("stats: iterate focus day: %w", err)
		}
	}

	out.Entries = make([]FocusEntry, 0, len(acc))
	for _, e := range acc {
		out.Entries = append(out.Entries, e)
	}
	if groupBy == "day" {
		sort.Slice(out.Entries, func(i, j int) bool { return out.Entries[i].Key < out.Entries[j].Key })
	} else {
		sort.Slice(out.Entries, func(i, j int) bool {
			if out.Entries[i].Seconds != out.Entries[j].Seconds {
				return out.Entries[i].Seconds > out.Entries[j].Seconds
			}
			return out.Entries[i].Key < out.Entries[j].Key
		})
	}
	return out, nil
}

// sqliteTimeBound 把时间转成与 SQLite TEXT 时间戳可比较的 UTC 边界字符串。
// 省略零小数部分，与 CURRENT_TIMESTAMP（无时区后缀）以及
// mattn/go-sqlite3 绑定 time.Time 产生的 "+00:00" 后缀均可正确比较。
func sqliteTimeBound(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05.999999")
}

var sqliteTimeLayouts = []string{
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05-07:00",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	time.RFC3339Nano,
	time.RFC3339,
}

// parseSQLTime 解析 SQLite 中 TIMESTAMP 列的常见文本形态；无时区后缀按 UTC。
func parseSQLTime(raw string) (time.Time, error) {
	for _, layout := range sqliteTimeLayouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", raw)
}
