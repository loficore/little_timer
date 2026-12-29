package mcp

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"little-timer/internal/domain"
	httpapp "little-timer/internal/http/app"
	"little-timer/internal/tasks"
)

// ---- 项目 / 标签 / 导入工具输入输出 ----

// ProjectDTO 是项目出参形状，与 HTTP handler 的 JSON 契约保持一致。
type ProjectDTO struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Color      string  `json:"color"`
	OrderIndex int64   `json:"order_index"`
	ArchivedAt *string `json:"archived_at,omitempty"`
	Version    int64   `json:"version"`
	CreatedAt  string  `json:"created_at"`
	UpdatedAt  string  `json:"updated_at"`
}

// TagDTO 是标签出参形状，与 HTTP handler 的 JSON 契约保持一致。
type TagDTO struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Color   string `json:"color"`
	Version int64  `json:"version"`
}

func toProjectDTO(p domain.Project) ProjectDTO {
	dto := ProjectDTO{
		ID:         p.ID,
		Name:       p.Name,
		Color:      p.Color,
		OrderIndex: p.OrderIndex,
		Version:    p.Version,
		CreatedAt:  p.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt:  p.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if p.ArchivedAt != nil {
		s := p.ArchivedAt.Format("2006-01-02T15:04:05Z07:00")
		dto.ArchivedAt = &s
	}
	return dto
}

func toTagDTO(t domain.Tag) TagDTO {
	return TagDTO{
		ID:      t.ID,
		Name:    t.Name,
		Color:   t.Color,
		Version: t.Version,
	}
}

type projectListIn struct {
	IncludeArchived *bool `json:"include_archived,omitempty" jsonschema:"include archived projects"`
}

type projectListOut struct {
	Projects []ProjectDTO `json:"projects"`
}

type projectCreateIn struct {
	Name       string `json:"name" jsonschema:"project name"`
	Color      string `json:"color,omitempty" jsonschema:"project color (hex)"`
	OrderIndex int64  `json:"order_index,omitempty" jsonschema:"manual order index"`
}

type projectOut struct {
	Project ProjectDTO `json:"project"`
}

type projectUpdateIn struct {
	ID         int64   `json:"id" jsonschema:"project id"`
	Version    int64   `json:"version" jsonschema:"optimistic-lock version of the project"`
	Name       *string `json:"name,omitempty" jsonschema:"new project name"`
	Color      *string `json:"color,omitempty" jsonschema:"new project color"`
	OrderIndex *int64  `json:"order_index,omitempty" jsonschema:"manual order index"`
	Archived   *bool   `json:"archived,omitempty" jsonschema:"archive or unarchive the project"`
}

type projectDeleteIn struct {
	ID      int64 `json:"id" jsonschema:"project id"`
	Version int64 `json:"version" jsonschema:"optimistic-lock version of the project"`
}

type projectDeleteOut struct {
	Deleted bool `json:"deleted"`
}

type tagListOut struct {
	Tags []TagDTO `json:"tags"`
}

type tagCreateIn struct {
	Name  string `json:"name" jsonschema:"tag name"`
	Color string `json:"color,omitempty" jsonschema:"tag color (hex)"`
}

type tagOut struct {
	Tag TagDTO `json:"tag"`
}

type tagDeleteIn struct {
	ID      int64 `json:"id" jsonschema:"tag id"`
	Version int64 `json:"version" jsonschema:"optimistic-lock version of the tag"`
}

type tagDeleteOut struct {
	Deleted bool `json:"deleted"`
}

type taskImportIn struct {
	Format string `json:"format,omitempty" jsonschema:"import format: json (default) or markdown"`
	Data   string `json:"data" jsonschema:"import payload text (JSON or Markdown checklist source)"`
}

// registerProjectTools 注册项目 CRUD 工具。
func registerProjectTools(s *sdk.Server, a *httpapp.App) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "project_list",
		Description: "List todo projects; archived projects are hidden unless include_archived is true.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in projectListIn) (*sdk.CallToolResult, projectListOut, error) {
		includeArchived := in.IncludeArchived != nil && *in.IncludeArchived
		projects, err := taskOps(a).ListProjects(includeArchived)
		if err != nil {
			return toolErrorResult(err, "list failed"), projectListOut{}, nil
		}
		out := projectListOut{Projects: make([]ProjectDTO, 0, len(projects))}
		for _, p := range projects {
			out.Projects = append(out.Projects, toProjectDTO(p))
		}
		return textResult(fmt.Sprintf("found %d project(s)", len(out.Projects))), out, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "project_create",
		Description: "Create a todo project with a name, optional color and order index.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in projectCreateIn) (*sdk.CallToolResult, projectOut, error) {
		ops := taskOps(a)
		id, err := ops.CreateProject(tasks.ProjectInput{
			Name:       in.Name,
			Color:      in.Color,
			OrderIndex: in.OrderIndex,
		})
		if err != nil {
			return toolErrorResult(err, "create failed"), projectOut{}, nil
		}
		p, err := ops.GetProject(id)
		if err != nil {
			return toolErrorResult(err, "create failed"), projectOut{}, nil
		}
		dto := toProjectDTO(p)
		return textResult(fmt.Sprintf("created project #%d: %s", dto.ID, dto.Name)), projectOut{Project: dto}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "project_update",
		Description: "Update or archive a project with optimistic locking (version required).",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in projectUpdateIn) (*sdk.CallToolResult, projectOut, error) {
		p, err := taskOps(a).UpdateProject(in.ID, tasks.ProjectPatch{
			Name:       in.Name,
			Color:      in.Color,
			OrderIndex: in.OrderIndex,
			Archived:   in.Archived,
		}, in.Version)
		if err != nil {
			return toolErrorResult(err, "update failed"), projectOut{}, nil
		}
		dto := toProjectDTO(p)
		return textResult(fmt.Sprintf("updated project #%d: %s", dto.ID, dto.Name)), projectOut{Project: dto}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "project_delete",
		Description: "Delete a project with optimistic locking (version required).",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in projectDeleteIn) (*sdk.CallToolResult, projectDeleteOut, error) {
		if err := taskOps(a).DeleteProject(in.ID, in.Version); err != nil {
			return toolErrorResult(err, "delete failed"), projectDeleteOut{}, nil
		}
		return textResult(fmt.Sprintf("deleted project #%d", in.ID)), projectDeleteOut{Deleted: true}, nil
	})
}

// registerTagTools 注册标签工具。
func registerTagTools(s *sdk.Server, a *httpapp.App) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "tag_list",
		Description: "List all todo tags.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in noArgsIn) (*sdk.CallToolResult, tagListOut, error) {
		tags, err := taskOps(a).ListTags()
		if err != nil {
			return toolErrorResult(err, "list failed"), tagListOut{}, nil
		}
		out := tagListOut{Tags: make([]TagDTO, 0, len(tags))}
		for _, t := range tags {
			out.Tags = append(out.Tags, toTagDTO(t))
		}
		return textResult(fmt.Sprintf("found %d tag(s)", len(out.Tags))), out, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "tag_create",
		Description: "Create a todo tag with a name and optional color.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in tagCreateIn) (*sdk.CallToolResult, tagOut, error) {
		ops := taskOps(a)
		id, err := ops.CreateTag(in.Name, in.Color)
		if err != nil {
			return toolErrorResult(err, "create failed"), tagOut{}, nil
		}
		tag, err := ops.GetTag(id)
		if err != nil {
			return toolErrorResult(err, "create failed"), tagOut{}, nil
		}
		dto := toTagDTO(tag)
		return textResult(fmt.Sprintf("created tag #%d: %s", dto.ID, dto.Name)), tagOut{Tag: dto}, nil
	})

	sdk.AddTool(s, &sdk.Tool{
		Name:        "tag_delete",
		Description: "Delete a todo tag with optimistic locking (version required).",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in tagDeleteIn) (*sdk.CallToolResult, tagDeleteOut, error) {
		if err := taskOps(a).DeleteTag(in.ID, in.Version); err != nil {
			return toolErrorResult(err, "delete failed"), tagDeleteOut{}, nil
		}
		return textResult(fmt.Sprintf("deleted tag #%d", in.ID)), tagDeleteOut{Deleted: true}, nil
	})
}

// registerImportTool 注册任务导入工具。
func registerImportTool(s *sdk.Server, a *httpapp.App) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "task_import",
		Description: "Import tasks from JSON or Markdown checklist text; creates missing projects and tags and reports per-item errors.",
	}, func(ctx context.Context, req *sdk.CallToolRequest, in taskImportIn) (*sdk.CallToolResult, tasks.ImportResult, error) {
		format := strings.TrimSpace(in.Format)
		if format == "" {
			format = "json"
		}
		res, err := taskOps(a).Import(format, []byte(in.Data))
		if err != nil {
			return toolErrorResult(err, "import failed"), tasks.ImportResult{}, nil
		}
		summary := fmt.Sprintf("imported %d task(s), %d subtask(s), %d project(s), %d tag(s), %d error(s)",
			res.CreatedTasks, res.CreatedSubtasks, res.CreatedProjects, res.CreatedTags, len(res.Errors))
		return textResult(summary), res, nil
	})
}
