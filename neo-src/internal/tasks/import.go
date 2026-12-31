package tasks

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"little-timer/internal/domain"
	"little-timer/internal/storage"
)

// maxImportLines 是导入数据的最大行数（spec §6.3）。
const maxImportLines = 5000

// 导入相关哨兵错误。
var (
	// ErrImportTooLarge 表示导入数据超过行数上限。
	ErrImportTooLarge = &Error{Code: "import_too_large", Message: "import too large"}
	// ErrInvalidImportFormat 表示不支持的导入格式。
	ErrInvalidImportFormat = &Error{Code: "invalid_format", Message: "unsupported import format"}
	// ErrInvalidImportData 表示导入数据无法解析。
	ErrInvalidImportData = &Error{Code: "invalid_import_data", Message: "invalid import data"}
	// errInvalidImportedStatus 表示 JSON 任务 status 非法。
	errInvalidImportedStatus = &Error{Code: "invalid_status", Message: "invalid status"}
)

// ImportResult 是导入结果（HTTP 200 返回，即使存在逐条错误）。
type ImportResult struct {
	CreatedTasks    int           `json:"created_tasks"`
	CreatedSubtasks int           `json:"created_subtasks"`
	CreatedProjects int           `json:"created_projects"`
	CreatedTags     int           `json:"created_tags"`
	Errors          []ImportError `json:"errors"`
}

// ImportError 是单条导入错误。Markdown 用 Line，JSON 用 Index（均从 1 起）。
type ImportError struct {
	Line    int    `json:"line,omitempty"`
	Index   int    `json:"index,omitempty"`
	Message string `json:"message"`
}

// Import 按 format（json|markdown）导入数据：只新增不覆盖，自动创建缺失
// 的项目/标签，任务 source='import'；单条非法不中止其他条。
func (o *Operations) Import(format string, data []byte) (ImportResult, error) {
	if countImportLines(data) > maxImportLines {
		return ImportResult{}, ErrImportTooLarge
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		return o.importJSON(data)
	case "markdown", "md":
		return o.importMarkdown(data)
	default:
		return ImportResult{}, ErrInvalidImportFormat
	}
}

func countImportLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	s := strings.TrimSuffix(string(data), "\n")
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

// importer 承载一次导入的上下文（已有项目/标签缓存与计数）。
type importer struct {
	ops      *Operations
	res      *ImportResult
	projects map[string]int64
	tags     map[string]bool // lower-case 名称
}

func (im *importer) loadExisting() error {
	projects, err := im.ops.store.ListProjects(true)
	if err != nil {
		return err
	}
	im.projects = make(map[string]int64, len(projects))
	for _, p := range projects {
		im.projects[p.Name] = p.ID
	}
	tags, err := im.ops.store.ListTags()
	if err != nil {
		return err
	}
	im.tags = make(map[string]bool, len(tags))
	for _, tg := range tags {
		im.tags[strings.ToLower(tg.Name)] = true
	}
	return nil
}

// ensureProject 按名称复用或创建项目；新建时计数。
func (im *importer) ensureProject(name, color string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, ErrProjectNameRequired
	}
	if id, ok := im.projects[name]; ok {
		return id, nil
	}
	id, err := im.ops.CreateProject(ProjectInput{Name: name, Color: color})
	if err != nil {
		if errors.Is(err, ErrProjectNameTaken) {
			// 并发或大小写差异下已存在：重新读取并复用。
			projects, lerr := im.ops.store.ListProjects(true)
			if lerr != nil {
				return 0, err
			}
			for _, p := range projects {
				if p.Name == name {
					im.projects[name] = p.ID
					return p.ID, nil
				}
			}
		}
		return 0, err
	}
	im.projects[name] = id
	im.res.CreatedProjects++
	return id, nil
}

// ensureTag 按名称复用或创建标签（大小写不敏感）；新建时计数。
func (im *importer) ensureTag(name, color string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	key := strings.ToLower(name)
	if im.tags[key] {
		return nil
	}
	if _, err := im.ops.CreateTag(name, color); err != nil {
		if errors.Is(err, ErrTagNameTaken) {
			im.tags[key] = true
			return nil
		}
		return err
	}
	im.tags[key] = true
	im.res.CreatedTags++
	return nil
}

func (o *Operations) importJSON(data []byte) (ImportResult, error) {
	var payload ExportPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ImportResult{}, ErrInvalidImportData
	}
	res := ImportResult{Errors: make([]ImportError, 0)}
	im := &importer{ops: o, res: &res}
	if err := im.loadExisting(); err != nil {
		return ImportResult{}, err
	}
	for i, p := range payload.Projects {
		if _, err := im.ensureProject(p.Name, p.Color); err != nil {
			res.Errors = append(res.Errors, ImportError{Index: i + 1, Message: "project: " + err.Error()})
		}
	}
	for i, tg := range payload.Tags {
		if err := im.ensureTag(tg.Name, tg.Color); err != nil {
			res.Errors = append(res.Errors, ImportError{Index: i + 1, Message: "tag: " + err.Error()})
		}
	}
	for i := range payload.Tasks {
		im.importTaskJSON(&payload.Tasks[i], nil, i+1)
	}
	return res, nil
}

// importTaskJSON 导入一条 JSON 任务；subtasks 递归导入为子任务。
// 忽略 ID/Version/BlockedBy：不覆盖既有任务、不触发重复生成。
func (im *importer) importTaskJSON(t *ExportTask, parentID *int64, index int) {
	title := strings.TrimSpace(t.Title)
	if title == "" {
		im.res.Errors = append(im.res.Errors, ImportError{Index: index, Message: "title required"})
		return
	}

	var projectID *int64
	if strings.TrimSpace(t.ProjectName) != "" {
		pid, err := im.ensureProject(t.ProjectName, "")
		if err != nil {
			im.res.Errors = append(im.res.Errors, ImportError{Index: index, Message: "project: " + err.Error()})
			return
		}
		projectID = &pid
	}

	var tags []string
	for _, raw := range t.TagNames {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if err := im.ensureTag(name, ""); err != nil {
			im.res.Errors = append(im.res.Errors, ImportError{Index: index, Message: "tag: " + err.Error()})
			return
		}
		tags = append(tags, name)
	}

	in := CreateInput{
		Title:            title,
		Notes:            t.Notes,
		Source:           "import",
		ProjectID:        projectID,
		Tags:             tags,
		DueDate:          t.DueDate,
		ScheduledStart:   t.ScheduledStart,
		ScheduledEnd:     t.ScheduledEnd,
		EstimatedMinutes: t.EstimatedMinutes,
		ParentID:         parentID,
		RecurrenceRule:   t.RecurrenceRule,
		RecurrenceCount:  t.RecurrenceCount,
		RecurrenceUntil:  t.RecurrenceUntil,
	}
	if strings.TrimSpace(t.ContextTag) != "" {
		ct := t.ContextTag
		in.ContextTag = &ct
	}
	if t.PriorityScore != 0 {
		v := t.PriorityScore
		in.PriorityScore = &v
	}
	if t.UrgencyScore != 0 {
		v := t.UrgencyScore
		in.UrgencyScore = &v
	}
	if t.EnergyRequired != 0 {
		v := t.EnergyRequired
		in.EnergyRequired = &v
	}

	id, err := im.ops.Create(in)
	if err != nil {
		im.res.Errors = append(im.res.Errors, ImportError{Index: index, Message: err.Error()})
		return
	}
	if parentID == nil {
		im.res.CreatedTasks++
	} else {
		im.res.CreatedSubtasks++
	}

	if st := strings.ToLower(strings.TrimSpace(t.Status)); st != "" && st != string(domain.TaskStatusActive) {
		if err := im.ops.applyImportedStatus(id, st); err != nil {
			im.res.Errors = append(im.res.Errors, ImportError{Index: index, Message: "status: " + err.Error()})
		}
	}

	for si := range t.Subtasks {
		im.importTaskJSON(&t.Subtasks[si], &id, si+1)
	}
}

// applyImportedStatus 直接写 status/completed_at，绕过 Update 的重复生成与
// 阻塞检查逻辑（导入不触发重复，且 JSON 的 blocked_by 已被丢弃）。
func (o *Operations) applyImportedStatus(id int64, status string) error {
	if !domain.IsValidTaskStatus(status) {
		return errInvalidImportedStatus
	}
	sd := domain.TaskStatus(status)
	if sd == domain.TaskStatusActive {
		return nil
	}
	row, _, err := o.store.GetTask(id)
	if err != nil {
		return err
	}
	if row == nil {
		return ErrNotFound
	}
	if row.Status == sd {
		return nil
	}
	fields := storage.TaskUpdateFields{Status: &sd}
	if sd == domain.TaskStatusDone {
		now := time.Now().UTC()
		fields.CompletedAt = &now
	}
	return o.store.UpdateTask(id, fields, row.Version)
}

func (o *Operations) importMarkdown(data []byte) (ImportResult, error) {
	res := ImportResult{Errors: make([]ImportError, 0)}
	im := &importer{ops: o, res: &res}
	if err := im.loadExisting(); err != nil {
		return ImportResult{}, err
	}

	lines := strings.Split(string(data), "\n")
	var currentParent *int64
	for i, raw := range lines {
		lineNo := i + 1
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		trimmedLeft := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmedLeft)
		isSubtask := indent >= 2
		if !isSubtask {
			// 新的顶层行（无论是否合法）都会结束上一条顶层任务。
			currentParent = nil
		}

		rest, done, ok := parseChecklistLine(trimmedLeft)
		if !ok {
			res.Errors = append(res.Errors, ImportError{Line: lineNo, Message: "invalid checklist line"})
			continue
		}
		content, perr := parseMarkdownContent(rest)
		if perr != nil {
			res.Errors = append(res.Errors, ImportError{Line: lineNo, Message: perr.Error()})
			continue
		}
		if isSubtask && currentParent == nil {
			res.Errors = append(res.Errors, ImportError{Line: lineNo, Message: "subtask without parent task"})
			continue
		}

		var projectID *int64
		if content.projectName != "" {
			pid, err := im.ensureProject(content.projectName, "")
			if err != nil {
				res.Errors = append(res.Errors, ImportError{Line: lineNo, Message: "project: " + err.Error()})
				continue
			}
			projectID = &pid
		}
		tags := make([]string, 0, len(content.tags))
		tagErr := error(nil)
		for _, tg := range content.tags {
			if err := im.ensureTag(tg, ""); err != nil {
				tagErr = err
				break
			}
			tags = append(tags, tg)
		}
		if tagErr != nil {
			res.Errors = append(res.Errors, ImportError{Line: lineNo, Message: "tag: " + tagErr.Error()})
			continue
		}

		in := CreateInput{
			Title:            content.title,
			Source:           "import",
			ProjectID:        projectID,
			Tags:             tags,
			DueDate:          content.dueDate,
			EstimatedMinutes: content.estimatedMinutes,
		}
		if isSubtask {
			in.ParentID = currentParent
		}
		id, err := o.Create(in)
		if err != nil {
			res.Errors = append(res.Errors, ImportError{Line: lineNo, Message: err.Error()})
			continue
		}
		if isSubtask {
			res.CreatedSubtasks++
		} else {
			res.CreatedTasks++
			parentID := id
			currentParent = &parentID
		}
		if done {
			if err := o.applyImportedStatus(id, string(domain.TaskStatusDone)); err != nil {
				res.Errors = append(res.Errors, ImportError{Line: lineNo, Message: "status: " + err.Error()})
			}
		}
	}
	return res, nil
}

// parseChecklistLine 解析 `- [ ] 内容` / `- [x] 内容`（已去左侧缩进）。
func parseChecklistLine(s string) (rest string, done bool, ok bool) {
	if len(s) < 5 || s[0] != '-' || s[1] != ' ' || s[2] != '[' || s[4] != ']' {
		return "", false, false
	}
	switch s[3] {
	case ' ':
		done = false
	case 'x', 'X':
		done = true
	default:
		return "", false, false
	}
	if len(s) == 5 {
		return "", done, true
	}
	if s[5] != ' ' {
		return "", false, false
	}
	return s[6:], done, true
}

type markdownContent struct {
	title            string
	tags             []string
	projectName      string
	dueDate          *string
	estimatedMinutes int64
}

// parseMarkdownContent 从行内文本剥离标记（#tag/@project:/@due:/@est:），
// 其余空白分隔的 token 拼回标题。
func parseMarkdownContent(content string) (markdownContent, error) {
	var out markdownContent
	var titleTokens []string
	for _, tok := range strings.Fields(content) {
		switch {
		case strings.HasPrefix(tok, "#") && len(tok) > 1:
			out.tags = append(out.tags, tok[1:])
		case strings.HasPrefix(tok, "@project:") && len(tok) > len("@project:"):
			out.projectName = tok[len("@project:"):]
		case strings.HasPrefix(tok, "@due:"):
			v := tok[len("@due:"):]
			if _, err := time.Parse("2006-01-02", v); err != nil {
				return out, errors.New("invalid due date")
			}
			due := v
			out.dueDate = &due
		case strings.HasPrefix(tok, "@est:"):
			n, err := strconv.ParseInt(tok[len("@est:"):], 10, 64)
			if err != nil || n <= 0 {
				return out, errors.New("invalid estimate")
			}
			out.estimatedMinutes = n
		default:
			titleTokens = append(titleTokens, tok)
		}
	}
	out.title = strings.Join(titleTokens, " ")
	if strings.TrimSpace(out.title) == "" {
		return out, errors.New("title required")
	}
	return out, nil
}
