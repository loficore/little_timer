// Package handlers —— /api/tags/* 端点。
package handlers

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"little-timer/internal/domain"
	"little-timer/internal/http/middleware"
	"little-timer/internal/tasks"
)

// TagDTO 是标签出参形状。
type TagDTO struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Color   string `json:"color"`
	Version int64  `json:"version"`
}

func toTagDTO(t domain.Tag) TagDTO {
	return TagDTO{
		ID:      t.ID,
		Name:    t.Name,
		Color:   t.Color,
		Version: t.Version,
	}
}

func respondTagError(c *gin.Context, err error, fallback string) {
	var de *tasks.Error
	if errors.As(err, &de) {
		switch de.Code {
		case tasks.ErrVersionConflict.Code:
			respondVersionConflict(c, "", true, nil)
			return
		case tasks.ErrTagNameRequired.Code:
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": de.Message, "code": de.Code})
			return
		case tasks.ErrTagNameTaken.Code:
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": de.Message, "code": de.Code})
			return
		case tasks.ErrNotFound.Code:
			c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "tag not found"})
			return
		}
	}
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": fallback})
}

// TagList GET /api/tags
func TagList(c *gin.Context) {
	a := appFromCtx(c)
	tags, err := taskOps(a).ListTags()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "list failed"})
		return
	}
	out := make([]TagDTO, 0, len(tags))
	for _, t := range tags {
		out = append(out, toTagDTO(t))
	}
	c.JSON(http.StatusOK, out)
}

// TagCreate POST /api/tags
func TagCreate(c *gin.Context) {
	a := appFromCtx(c)
	var req struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid json"})
		return
	}
	id, err := taskOps(a).CreateTag(req.Name, req.Color)
	if err != nil {
		respondTagError(c, err, "create failed")
		return
	}
	tag, err := taskOps(a).GetTag(id)
	if err != nil {
		respondTagError(c, err, "create failed")
		return
	}
	c.JSON(http.StatusOK, toTagDTO(tag))
}

// TagDelete DELETE /api/tags/:id
func TagDelete(c *gin.Context) {
	a := appFromCtx(c)
	id, err := parseInt64Param(c, "id")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid id"})
		return
	}
	if err := taskOps(a).DeleteTag(id, middleware.GetVersion(c)); err != nil {
		respondTagError(c, err, "delete failed")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
