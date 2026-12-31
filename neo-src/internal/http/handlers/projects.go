// Package handlers —— /api/projects/* 端点。
package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"little-timer/internal/domain"
	"little-timer/internal/http/middleware"
	"little-timer/internal/tasks"
)

// ProjectDTO 是项目出参形状。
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

func respondProjectError(c *gin.Context, err error, fallback string) {
	var de *tasks.Error
	if errors.As(err, &de) {
		switch de.Code {
		case tasks.ErrVersionConflict.Code:
			respondVersionConflict(c, "", true, nil)
			return
		case tasks.ErrProjectNameRequired.Code:
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": de.Message, "code": de.Code})
			return
		case tasks.ErrProjectNameTaken.Code:
			c.JSON(http.StatusConflict, gin.H{"success": false, "error": de.Message, "code": de.Code})
			return
		case tasks.ErrNotFound.Code:
			c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "project not found"})
			return
		}
	}
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": fallback})
}

// ProjectList GET /api/projects?include_archived=true|false
func ProjectList(c *gin.Context) {
	a := appFromCtx(c)
	includeArchived := false
	if raw := c.Query("include_archived"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid include_archived"})
			return
		}
		includeArchived = v
	}
	projects, err := taskOps(a).ListProjects(includeArchived)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "list failed"})
		return
	}
	out := make([]ProjectDTO, 0, len(projects))
	for _, p := range projects {
		out = append(out, toProjectDTO(p))
	}
	c.JSON(http.StatusOK, out)
}

// ProjectCreate POST /api/projects
func ProjectCreate(c *gin.Context) {
	a := appFromCtx(c)
	var req struct {
		Name       string `json:"name"`
		Color      string `json:"color"`
		OrderIndex int64  `json:"order_index"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid json"})
		return
	}
	id, err := taskOps(a).CreateProject(tasks.ProjectInput{
		Name:       req.Name,
		Color:      req.Color,
		OrderIndex: req.OrderIndex,
	})
	if err != nil {
		respondProjectError(c, err, "create failed")
		return
	}
	p, err := taskOps(a).GetProject(id)
	if err != nil {
		respondProjectError(c, err, "create failed")
		return
	}
	c.JSON(http.StatusOK, toProjectDTO(p))
}

// ProjectUpdate PATCH /api/projects/:id
func ProjectUpdate(c *gin.Context) {
	a := appFromCtx(c)
	id, err := parseInt64Param(c, "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid id"})
		return
	}
	var body map[string]any
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid json"})
		return
	}
	var patch tasks.ProjectPatch
	if v, ok := body["name"].(string); ok {
		patch.Name = &v
	}
	if v, ok := body["color"].(string); ok {
		patch.Color = &v
	}
	if v, ok := body["order_index"].(float64); ok {
		o := int64(v)
		patch.OrderIndex = &o
	}
	if v, ok := body["archived"].(bool); ok {
		patch.Archived = &v
	}
	p, err := taskOps(a).UpdateProject(id, patch, middleware.GetVersion(c))
	if err != nil {
		respondProjectError(c, err, "update failed")
		return
	}
	c.JSON(http.StatusOK, toProjectDTO(p))
}

// ProjectDelete DELETE /api/projects/:id
func ProjectDelete(c *gin.Context) {
	a := appFromCtx(c)
	id, err := parseInt64Param(c, "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid id"})
		return
	}
	if err := taskOps(a).DeleteProject(id, middleware.GetVersion(c)); err != nil {
		respondProjectError(c, err, "delete failed")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
