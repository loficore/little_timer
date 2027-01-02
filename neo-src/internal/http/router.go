// Package http — Gin 路由。
//
// 所有 endpoint 统一挂在 `/api/<area>` 下。
//
// 中间件顺序: CORS（最外层）→ recovery（Gin 默认）→ auth → ConflictGuard。
// auth 中间件设置每请求 "app" 键，
// 处理器可通过 `c.MustGet("app")` 获取 App 束。
// ConflictGuard 强制所有 mutation 请求携带 `If-Match` header 或 body
// `version` 字段；读请求（GET/HEAD/OPTIONS）放行。具体乐观锁校验在
// storage 层 `updateWithVersion`（Task 4）。
package http

import (
	"io/fs"
	"net/http"

	"github.com/gin-gonic/gin"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"little-timer/internal/http/app"
	"little-timer/internal/http/handlers"
	"little-timer/internal/http/middleware"
	"little-timer/internal/mcp"
)

// NewRouter 创建并注册全部 HTTP 路由的 Gin 引擎。
// `corsOrigin` 控制 Access-Control-Allow-Origin 响应头；
// 开发环境传 "*"，生产环境传具体 origin。
func NewRouter(a *app.App, corsOrigin string) *gin.Engine {
	return newRouter(a, corsOrigin, nil, nil, "")
}

// NewRouterWithUI 与 NewRouter 相同，但额外把 uiFS 作为前端静态资源根。
// uiFS 为 nil 时退化为 NewRouter 的占位页行为。
func NewRouterWithUI(a *app.App, corsOrigin string, uiFS fs.FS) *gin.Engine {
	return newRouter(a, corsOrigin, uiFS, nil, "")
}

// NewRouterWithControl 在 NewRouterWithUI 的基础上挂上 /control/* 控制端点
// （单实例发现 / 唤醒窗口 / 退出），鉴权用实例 token。
//
// ctl 为 nil 时端点返回 501（http-only 形态没有控制实现）；token 为空时
// 所有 /control/* 请求都按 404 处理（不泄露端点存在性）。
func NewRouterWithControl(a *app.App, corsOrigin string, uiFS fs.FS, ctl Control, token string) *gin.Engine {
	return newRouter(a, corsOrigin, uiFS, ctl, token)
}

func newRouter(a *app.App, corsOrigin string, uiFS fs.FS, ctl Control, token string) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(middleware.CORS(corsOrigin))
	r.Use(middleware.Auth(a))

	// ConflictGuard 全局作用域(Review focus,Task 3 / Task 8 复用):
	//
	//  - 下面这一行 `api.Use(middleware.RequireVersionForMutation())` 是
	//    **所有** `/api/*` 路径(包括嵌套 group: /api/tasks、
	//    /api/schedule、/api/settings、...)共用的 mutation 闸门。任何
	//    新增的 POST/PATCH/PUT/DELETE 端点都必须挂在 api 之下才能享受
	//    该中间件;否则请求会绕过乐观锁校验。
	//
	//  - 前端契约:浏览器 mutation 必须带 `If-Match: "<version>"` header
	//    (Node 端 fetch 兼容 CORS preflight 同样使用),或 body 内显式
	//    `version` 字段(浏览器端 fetch 走这个,避免 CORS preflight 因
	//    Access-Control-Allow-Headers 未列 if-match 而被拒)。两者缺失
	//    即 400。
	//
	//  - 没有 version 语义的资源(创建新记录、scheduler run
	//    等)用 `"0"` 作为合法的存在性 token——语义是"随便一个非空版本号
	//    通过闸门",真正的乐观锁语义(0 行 → 409)由 storage 层
	//    updateWithVersion / 新引入的 DeleteTask(version) /
	//    UpdateSubtask(version) 集中判定。
	//
	//  - 当前实现是 process-wide 单点风险:把所有 mutation 锁在一个闸门
	//    后,version 解析失败全 400。后续如需豁免单端点,通过白名单显式
	//    标记而非反注册中间件。
	// MCP Streamable HTTP 端点：与 /api 共用 Bearer token 鉴权，不走
	// ConflictGuard（工具入参自行携带 version）。
	mcpSrv := mcp.NewServer(a)
	r.Any("/mcp", middleware.Auth(a), gin.WrapH(sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return mcpSrv }, nil,
	)))

	api := r.Group("/api")
	api.Use(middleware.RequireVersionForMutation())

	registerRoot(r, uiFS)
	registerControl(r, ctl, token)
	registerVersion(api)
	registerTimer(api)
	registerHabits(api)
	registerSettings(api)
	registerTasks(api)
	registerProjects(api)
	registerTags(api)
	registerStats(api)
	registerSchedule(api)
	registerBackup(api)
	registerCredentials(api)
	registerWallpapers(api)
	registerEvents(api)

	return r
}

// registerVersion 注册 /api/version（只读构建信息，供 UI 显示版本号）。
func registerVersion(g *gin.RouterGroup) {
	g.GET("/version", handlers.VersionGet)
}

// 计时器路由。

func registerTimer(g *gin.RouterGroup) {
	g.GET("/state", handlers.TimerState)
	g.GET("/timer/state", handlers.TimerState)
	g.GET("/timer/progress", handlers.TimerProgress)
	g.GET("/timer/config", handlers.TimerConfig)
	g.POST("/start", handlers.TimerStart)
	g.POST("/pause", handlers.TimerPause)
	g.POST("/reset", handlers.TimerReset)
	g.POST("/finish", handlers.TimerFinish)
	g.POST("/mode", handlers.TimerMode)
	g.POST("/timer/finish", handlers.TimerFinish)
	g.POST("/timer/rest", handlers.TimerStartRest)
	g.POST("/timer/config", handlers.TimerUpdateConfig)
}

// 习惯路由。

func registerHabits(g *gin.RouterGroup) {
	g.GET("/habit-sets", handlers.HabitSetList)
	g.POST("/habit-sets", handlers.HabitSetCreate)
	g.PUT("/habit-sets/:id", handlers.HabitSetUpdate)
	g.DELETE("/habit-sets/:id", handlers.HabitSetDelete)

	g.GET("/habits", handlers.HabitList)
	g.POST("/habits", handlers.HabitCreate)
	g.PUT("/habits/:id", handlers.HabitUpdate)
	g.DELETE("/habits/:id", handlers.HabitDelete)
	g.GET("/habits/:id/detail", handlers.HabitDetail)
	g.GET("/habits/:id/stats", handlers.HabitStats)

	g.GET("/sessions", handlers.SessionList)
	g.POST("/sessions", handlers.SessionCreate)
	g.DELETE("/sessions/:id", handlers.SessionDelete)

	g.GET("/timer-sessions", handlers.TimerSessionList)
	g.POST("/timer-sessions", handlers.TimerSessionCreate)
	g.PUT("/timer-sessions/:id", handlers.TimerSessionUpdate)
	g.DELETE("/timer-sessions/:id", handlers.TimerSessionDelete)
}

// 设置路由。

func registerSettings(g *gin.RouterGroup) {
	g.GET("/settings", handlers.SettingsGet)
	g.POST("/settings", handlers.SettingsUpdate)
}

// 任务路由。

func registerTasks(g *gin.RouterGroup) {
	tg := g.Group("/tasks")
	tg.GET("", handlers.TaskList)
	tg.POST("", handlers.TaskCreate)
	// 导入导出必须注册在 /:id 之前，否则 Gin 路由冲突。
	tg.GET("/export", handlers.TasksExport)
	tg.POST("/import", handlers.TasksImport)
	tg.GET("/:id", handlers.TaskGet)
	tg.PATCH("/:id", handlers.TaskUpdate)
	tg.PATCH("/:id/scores", handlers.TaskScoresUpdate)
	tg.DELETE("/:id", handlers.TaskDelete)
	tg.POST("/:id/subtasks", handlers.SubtaskCreate)
	tg.PATCH("/:id/subtasks/:sub_id", handlers.SubtaskUpdate)
	tg.DELETE("/:id/subtasks/:sub_id", handlers.SubtaskDelete)
}

// 项目路由。

func registerProjects(g *gin.RouterGroup) {
	pg := g.Group("/projects")
	pg.GET("", handlers.ProjectList)
	pg.POST("", handlers.ProjectCreate)
	pg.PATCH("/:id", handlers.ProjectUpdate)
	pg.DELETE("/:id", handlers.ProjectDelete)
}

// 标签路由。

func registerTags(g *gin.RouterGroup) {
	tg := g.Group("/tags")
	tg.GET("", handlers.TagList)
	tg.POST("", handlers.TagCreate)
	tg.DELETE("/:id", handlers.TagDelete)
}

// 统计路由（只读）。

func registerStats(g *gin.RouterGroup) {
	sg := g.Group("/stats")
	sg.GET("/tasks", handlers.StatsTasks)
	sg.GET("/focus", handlers.StatsFocus)
}

// Scheduler 路由(Task 6):挂在 /api 路由组,继承 ConflictGuard。
//
// /run 接受 preview|apply;preview 不落库,apply 在事务里写
// scheduled_start/end 并乐观锁校验。/apply 接受显式 placements 集合,
// 用于 UI 拖拽后批量落库。
func registerSchedule(g *gin.RouterGroup) {
	g.POST("/schedule/run", handlers.ScheduleRun)
	g.POST("/schedule/apply", handlers.ScheduleApply)
}

// 备份路由。

func registerBackup(g *gin.RouterGroup) {
	g.GET("/backup/config", handlers.BackupConfigGet)
	g.POST("/backup/config", handlers.BackupConfigUpdate)
	g.POST("/backup/create", handlers.BackupCreate)
	g.POST("/backup/restore", handlers.BackupRestore)
	g.POST("/backup/restore/:name", handlers.BackupRestoreByName)
	g.GET("/backup/list", handlers.BackupList)
	g.GET("/backup/info", handlers.BackupInfo)
	g.DELETE("/backup/delete/:name", handlers.BackupDeleteByName)
	g.DELETE("/backup/:id", handlers.BackupDelete)
	g.POST("/backup/verify", handlers.BackupVerify)

	g.GET("/auth/status", handlers.AuthStatus)
	g.POST("/auth/enable", handlers.AuthEnable)
	g.POST("/auth/disable", handlers.AuthDisable)
}

// 凭据路由（issue #13）。取代 v1 的 /api/backup/master-password 与
// /api/backup/{unlock,lock} —— 凭据改由平台 keystore 托管，不再有"设/解锁
// 主口令"这组动作。"lock" 没有对应物：没有锁可上。

func registerCredentials(g *gin.RouterGroup) {
	g.GET("/credentials/status", handlers.CredentialsStatus)
	g.POST("/credentials/reset", handlers.CredentialsReset)
	// 主动唤起系统密钥环的原生解锁对话框(KWallet / gnome-keyring)。
	g.POST("/credentials/unlock", handlers.CredentialsUnlock)
}

// 壁纸路由。

func registerWallpapers(g *gin.RouterGroup) {
	wg := g.Group("/wallpapers")
	wg.POST("/from-url", handlers.WallpaperFromURL)
	wg.POST("", handlers.WallpaperUpload)
	wg.GET("", handlers.WallpaperList)
	wg.GET("/:id", handlers.WallpaperServe)
	wg.GET("/:id/thumb", handlers.WallpaperThumb)
	wg.DELETE("/:id", handlers.WallpaperDelete)
}

// SSE + 前端日志路由。

func registerEvents(g *gin.RouterGroup) {
	g.GET("/events", handlers.Events)
	g.POST("/log", handlers.FrontendLog)
}
