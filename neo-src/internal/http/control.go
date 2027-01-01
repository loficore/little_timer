package http

import (
	"crypto/subtle"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Control 是核心进程向 HTTP 层暴露的控制能力。
//
// 实例由 cmd/server 组装（webview 形态接 desktop.Supervisor；http-only
// 形态可以传 nil，端点返回 501，或传一个 Status().Mode == "http-only" 的
// 实现让 show-window 返回 409）。
type Control interface {
	ShowWindow() error
	Stop() error
	Status() ControlStatus
}

// ControlStatus 是 GET /control/ping 的主体来源（ok 字段由 handler 补）。
type ControlStatus struct {
	Mode          string `json:"mode"` // "webview" | "http-only"
	WindowRunning bool   `json:"window_running"`
}

// controlHandlers 持有控制端点需要的依赖（Control + 实例 token）。
type controlHandlers struct {
	ctl   Control
	token string
}

// authorize 校验 Authorization: Bearer <token>。
//
// 失败一律按 404 处理（不泄露端点存在性）：错误 token、缺失 header、
// 以及 token 未配置（""）都返回 false。比较用 constant-time。
func authorize(c *gin.Context, token string) bool {
	const prefix = "Bearer "
	header := c.GetHeader("Authorization")
	if len(header) <= len(prefix) || header[:len(prefix)] != prefix {
		return false
	}
	provided := header[len(prefix):]
	if token == "" || provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(token)) == 1
}

// controlNotFound 是所有鉴权失败的统一响应（404，不 Abort 之外的细节）。
func controlNotFound(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "not found"})
}

// controlUnavailable 在 ctl 未接线时响应 501。
func controlUnavailable(c *gin.Context) {
	c.JSON(http.StatusNotImplemented, gin.H{"error": "control not available"})
}

func (h controlHandlers) ping(c *gin.Context) {
	if !authorize(c, h.token) {
		controlNotFound(c)
		return
	}
	if h.ctl == nil {
		controlUnavailable(c)
		return
	}
	st := h.ctl.Status()
	c.JSON(http.StatusOK, gin.H{
		"ok":             true,
		"mode":           st.Mode,
		"window_running": st.WindowRunning,
	})
}

func (h controlHandlers) showWindow(c *gin.Context) {
	if !authorize(c, h.token) {
		controlNotFound(c)
		return
	}
	if h.ctl == nil {
		controlUnavailable(c)
		return
	}
	if h.ctl.Status().Mode == "http-only" {
		c.JSON(http.StatusConflict, gin.H{"error": "no window in http-only mode"})
		return
	}
	if err := h.ctl.ShowWindow(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h controlHandlers) stop(c *gin.Context) {
	if !authorize(c, h.token) {
		controlNotFound(c)
		return
	}
	if h.ctl == nil {
		controlUnavailable(c)
		return
	}
	if err := h.ctl.Stop(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// registerControl 把 /control/* 端点直接注册在引擎根上（不在 /api 组内，
// 因此不经过 RequireVersionForMutation；鉴权由 handler 内的实例 token
// 单独完成，并在 middleware.publicPathSet 中豁免应用级鉴权）。
func registerControl(r *gin.Engine, ctl Control, token string) {
	h := controlHandlers{ctl: ctl, token: token}
	r.GET("/control/ping", h.ping)
	r.POST("/control/show-window", h.showWindow)
	r.POST("/control/stop", h.stop)
}
