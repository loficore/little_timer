package tasks

import (
	"fmt"
	"strings"
)

// ExportMarkdown 以简化清单导出任务树（不含重复/依赖/精确排期）。
//
// 语法：顶格 `- [ ] 标题` / `- [x] 标题`；子任务缩进 2 空格；
// 行内标记 `#tag`、`@project:名称`、`@due:YYYY-MM-DD`、`@est:分钟`。
func (o *Operations) ExportMarkdown() (string, error) {
	payload, err := o.ExportJSON()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, t := range payload.Tasks {
		writeMarkdownTask(&b, t, 0)
		for _, s := range t.Subtasks {
			writeMarkdownTask(&b, s, 1)
		}
	}
	return b.String(), nil
}

func writeMarkdownTask(b *strings.Builder, t ExportTask, level int) {
	for i := 0; i < level; i++ {
		b.WriteString("  ")
	}
	if t.Status == "done" {
		b.WriteString("- [x] ")
	} else {
		b.WriteString("- [ ] ")
	}
	// 标题保持单行，避免换行破坏清单语法。
	title := strings.NewReplacer("\r", " ", "\n", " ").Replace(t.Title)
	b.WriteString(strings.TrimSpace(title))
	for _, tg := range t.TagNames {
		if strings.TrimSpace(tg) == "" {
			continue
		}
		b.WriteString(" #")
		b.WriteString(tg)
	}
	if t.ProjectName != "" {
		b.WriteString(" @project:")
		b.WriteString(t.ProjectName)
	}
	if t.DueDate != nil && *t.DueDate != "" {
		b.WriteString(" @due:")
		b.WriteString(*t.DueDate)
	}
	if t.EstimatedMinutes > 0 {
		fmt.Fprintf(b, " @est:%d", t.EstimatedMinutes)
	}
	b.WriteString("\n")
}
