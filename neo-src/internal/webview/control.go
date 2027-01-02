// 跨平台窗口控制辅助：不依赖 cgo / build tag，便于在无 webview 依赖的
// 环境里编译和测试。

package webview

// windowControl 是安全终止窗口主循环所需的最小能力集合；
// webview.WebView 满足它。
type windowControl interface {
	Dispatch(func())
	Terminate()
}

// terminateOnMainThread 通过库的跨线程投递原语，在主线程上终止窗口主循环。
//
// 为什么不能直接在信号 goroutine 里调 w.Terminate()：库的文档宣称
// Terminate 线程安全，但 Windows 后端的实现是 PostQuitMessage(0)，它把
// WM_QUIT 投到**调用线程**自己的消息队列；主循环的 GetMessageW 跑在
// 主 goroutine 锁定的主 OS 线程上，从信号 goroutine 调只会把 WM_QUIT
// 丢给一个没人泵的队列，主循环永不返回，进程挂死。
//
// Dispatch 在三个后端都把回调投到主线程执行：
//   - Windows：PostMessageW(m_message_window, WM_APP, ...) → 主线程 wndproc
//     → 在那里 Terminate → PostQuitMessage 落在主线程 → 主循环退出；
//   - GTK：g_idle_add_full 在 GTK 主线程（即主 goroutine）执行 → 在那里
//     Terminate → gtk_main_quit；
//   - Cocoa：dispatch_async_f 到主队列 → 在那里 Terminate → stop_run_loop。
func terminateOnMainThread(w windowControl) {
	w.Dispatch(func() { w.Terminate() })
}

// presentOnMainThread 经 Dispatch 把「把窗口带到前台」排到窗口主线程执行
// （GTK 的 gtk_window_present 必须在 GTK 主线程上调）。
//
// present 为 nil（非 Linux 或未带 webview tag 的构建）时什么也不做 ——
// Windows 的激活由核心侧 FindWindowW + SetForegroundWindow 完成，窗口进程
// 不需要响应信号。
func presentOnMainThread(w windowControl, present func()) {
	if present == nil {
		return
	}
	w.Dispatch(present)
}

// missingDisplay 报告当前环境是否缺少可用图形显示（仅 Linux 有意义）。
//
// Linux 上 gtk_init_check 失败会让 vendored webview_go 拿到空的原生句柄，
// 而库没有任何安全的可观测探针（Window() 会解引用空句柄直接崩溃）。
// 这里只挡住最常见的一种创建失败：DISPLAY 与 WAYLAND_DISPLAY 均未设置
// 时 gtk_init_check 必然失败。其余失败模式无法在触发前探测。
func missingDisplay(goos string, getenv func(string) string) bool {
	if goos != "linux" {
		return false
	}
	return getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == ""
}
