// Package webview 封装 github.com/webview/webview_go，把
// Little Timer UI 承载在原生窗口中。
//
// 架构：
//
//	┌──────────────┐     Run()     ┌─────────────┐
//	│  cmd/server  │ ────────────► │  webview.Run│
//	│  (Cobra)     │               │   （阻塞）  │
//	└──────────────┘               └─────────────┘
//	                                       │
//	                                       ▼
//	                       webview_go → libwebview → GTK/WKWebView/Edge
//
// HTTP server 已在后台 goroutine 中运行（由 cmd/server 启动）—— 本包
// 只负责窗口。用户关闭窗口时 Run() 返回，main.go 随即停止 HTTP server。
//
// GTK 检测：Linux 上缺 GTK/webkit 开发包时 `-tags webview` 在构建期就被
// pkg-config 拦下；而「库装好了但运行时没有显示」时 vendored 绑定拿到的
// 原生句柄为 nil，库没有提供安全的探针（Window() 会解引用空句柄崩溃）。
// 因此本包不做 pkg-config 探测（会拖慢每次启动），只挡住最常见的无显示
// 环境（Linux 上 DISPLAY 与 WAYLAND_DISPLAY 均未设置）。
//
// Build tags：
//
//   - `webview` —— 启用原生 webview_go 实现（`native.go`）。没有此 tag
//     时 `Run()` 返回友好错误，二进制仍能启动（HTTP server 继续服务）。
//     这符合 Go 生态“CGO 显式启用”的惯例，也让没有 GTK 的 CI / 发布
//     机器仍能产出可用的二进制。
//   - `embed_ui` —— 把窗口目标 URL 从 Vite 开发服务器（:5173）切换到
//     内嵌 HTTP server（:8080）。定义在 `url_embed.go`，仅当 `webview`
//     tag 同时设置时才有意义。
//   - `webkit41` —— Linux 上把链接目标从 webkit2gtk-4.0 切到 4.1。
//     由本地 fork（`third_party/webview_go`）提供；不设置时为 4.0。
package webview

import (
	"runtime"
)

// Title 是操作系统窗口栏显示的标题。
const Title = "Little Timer"

// DefaultSize 是初始窗口尺寸（CSS 像素）—— 特意设得紧凑
// （800x600），保证在 13 寸笔记本上可用。
const (
	DefaultWidth  = 800
	DefaultHeight = 600
)

// Run 打开 webview 窗口，导航到编译期 appURL，并阻塞直到用户关闭窗口。
// 不安装信号处理 —— 信号语义由调用方负责。返回底层实现的错误 ——
// 最常见的是构建时未加 `-tags webview` 的 "webview support not compiled in"。
func Run() error { return run() }

// RunURL 打开一个 webview 窗口导航到 url，阻塞直到用户关闭窗口或收到
// 终止信号（非 Windows：SIGINT/SIGTERM；Windows：Ctrl+C / os.Interrupt），
// 信号经 Dispatch 在主线程安全终止窗口主循环。Linux 上收到 SIGUSR2 时经
// Dispatch 在主线程调 gtk_window_present 把已有窗口带到前台（核心进程
// Activate() 的激活请求）。窗口关闭即返回 nil —— 窗口进程随后退出，
// 渲染进程随之释放。
func RunURL(url string) error { return runURL(url) }

// CheckLinuxDeps 是 Linux 上的尽力而为的预检查。非 Linux 平台返回
// (true, "")。我们不在启动时调用 pkg-config（webview.New() 的运行时
// 错误对常见场景已经足够）；但独立的 `little-timer doctor` 风格
// 子命令可以调用它，主动给出安装提示。
func CheckLinuxDeps() (bool, string) {
	if runtime.GOOS != "linux" {
		return true, ""
	}
	return false, missingDepsHint()
}

// missingDepsHint 返回 Linux 上 webview.New() 失败时显示的安装提示。
func missingDepsHint() string {
	return "❌ 未检测到可用 GTK/WebKit 组合。请安装：\n" +
		"  1) gtk3-devel + webkit2gtk-4.0-devel（默认构建）\n" +
		"  2) gtk3-devel + webkit2gtk-4.1-devel（构建加 -tags webkit41）\n"
}
