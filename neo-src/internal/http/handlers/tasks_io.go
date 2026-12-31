package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"little-timer/internal/tasks"
)

// TasksExport GET /api/tasks/export?format=json|markdown
func TasksExport(c *gin.Context) {
	a := appFromCtx(c)
	format := strings.ToLower(strings.TrimSpace(c.DefaultQuery("format", "json")))
	ops := taskOps(a)
	switch format {
	case "", "json":
		payload, err := ops.ExportJSON()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "export failed"})
			return
		}
		c.JSON(http.StatusOK, payload)
	case "markdown", "md":
		md, err := ops.ExportMarkdown()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "export failed"})
			return
		}
		c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(md))
	default:
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "unsupported format (allowed: json|markdown)",
			"code":    tasks.ErrInvalidImportFormat.Code,
		})
	}
}

// TasksImport POST /api/tasks/import body {"format":"json"|"markdown","data":...}
//
// data 约定为字符串（前端 JSON.stringify）；若直接给 JSON 对象也接受。
// 逐条错误不改变 HTTP 200；超过 5000 行返回 400 import_too_large。
func TasksImport(c *gin.Context) {
	a := appFromCtx(c)
	var req struct {
		Format string          `json:"format"`
		Data   json.RawMessage `json:"data"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid json"})
		return
	}

	data := []byte(nil)
	if len(req.Data) > 0 {
		if req.Data[0] == '"' {
			var s string
			if err := json.Unmarshal(req.Data, &s); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{
					"success": false,
					"error":   "invalid data",
					"code":    tasks.ErrInvalidImportData.Code,
				})
				return
			}
			data = []byte(s)
		} else if string(req.Data) != "null" {
			data = []byte(req.Data)
		}
	}

	format := strings.TrimSpace(req.Format)
	if format == "" {
		format = "json"
	}
	res, err := taskOps(a).Import(format, data)
	if err != nil {
		respondImportError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func respondImportError(c *gin.Context, err error) {
	var de *tasks.Error
	if errors.As(err, &de) {
		switch de.Code {
		case tasks.ErrImportTooLarge.Code:
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   de.Message,
				"code":    de.Code,
			})
			return
		case tasks.ErrInvalidImportFormat.Code:
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   de.Message,
				"code":    de.Code,
			})
			return
		case tasks.ErrInvalidImportData.Code:
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"error":   de.Message,
				"code":    de.Code,
			})
			return
		}
	}
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "import failed"})
}
