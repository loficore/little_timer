// Package handlers —— /api/stats/* 只读统计端点。
package handlers

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"little-timer/internal/http/app"
	"little-timer/internal/stats"
)

// statsLocation 按 settings 的时区偏移（UTC 小时数，默认 8）构造时区。
func statsLocation(a *app.App) *time.Location {
	offset := int8(8)
	if a != nil && a.Settings != nil {
		offset = a.Settings.Config().Basic.Timezone
	}
	return time.FixedZone("", int(offset)*3600)
}

// statsRange 解析 from/to 日期（YYYY-MM-DD，按 loc 时区），缺省为近 30 天
// （含今天）。返回的 [from, to) 以 to 次日 00:00 为右开边界。
func statsRange(c *gin.Context, loc *time.Location) (time.Time, time.Time, error) {
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	fromDate := today.AddDate(0, 0, -29)
	toDate := today

	if raw := c.Query("from"); raw != "" {
		t, err := time.ParseInLocation("2006-01-02", raw, loc)
		if err != nil {
			return time.Time{}, time.Time{}, errors.New("invalid from")
		}
		fromDate = t
	}
	if raw := c.Query("to"); raw != "" {
		t, err := time.ParseInLocation("2006-01-02", raw, loc)
		if err != nil {
			return time.Time{}, time.Time{}, errors.New("invalid to")
		}
		toDate = t
	}
	if fromDate.After(toDate) {
		return time.Time{}, time.Time{}, errors.New("invalid date range")
	}
	return fromDate, toDate.AddDate(0, 0, 1), nil
}

// StatsTasks GET /api/stats/tasks?from=YYYY-MM-DD&to=YYYY-MM-DD
func StatsTasks(c *gin.Context) {
	a := appFromCtx(c)
	loc := statsLocation(a)
	from, to, err := statsRange(c, loc)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	out, err := stats.QueryTaskStats(a.SQLite.DB(), from, to, loc)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "stats query failed"})
		return
	}
	c.JSON(http.StatusOK, out)
}

// StatsFocus GET /api/stats/focus?from=YYYY-MM-DD&to=YYYY-MM-DD&group_by=task|project|day
//
// group_by 缺省为 task；非法值返回 400。日期缺省范围同 /api/stats/tasks。
func StatsFocus(c *gin.Context) {
	a := appFromCtx(c)
	loc := statsLocation(a)
	groupBy := c.DefaultQuery("group_by", "task")
	switch groupBy {
	case "task", "project", "day":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid group_by"})
		return
	}
	from, to, err := statsRange(c, loc)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	out, err := stats.QueryFocusStats(a.SQLite.DB(), from, to, groupBy)
	if err != nil {
		if errors.Is(err, stats.ErrInvalidGroupBy) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "invalid group_by"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "stats query failed"})
		return
	}
	c.JSON(http.StatusOK, out)
}
