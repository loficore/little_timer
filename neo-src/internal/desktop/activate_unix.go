//go:build !windows

// 非 Windows 平台的窗口激活与优雅关闭：给窗口子进程发信号，窗口进程侧在
// internal/webview/signals_unix.go 里处理（SIGUSR2 → gtk_window_present；
// SIGTERM → 安全终止窗口主循环）。
//
// 激活信号用 SIGUSR2 而不是 SIGUSR1：WebKitGTK 的 JavaScriptCore 在 Linux
// 上用 SIGUSR1 做 GC 线程暂停（默认值，见 JSC_SIGNAL_FOR_GC）。窗口进程
// 装 Go 信号处理器接管 SIGUSR1 会把 JSC 的处理器顶掉，JSC 做 GC 时等不到
// 线程暂停直接 SIGSEGV（真实桌面验收时复现过）。SIGUSR2 不被 JSC/GTK/Go
// runtime 占用。

package desktop

import (
	"os"
	"syscall"
)

// activateProcess 请求已有窗口把窗口带到前台（SIGUSR2）。
func activateProcess(p *os.Process) error {
	return p.Signal(syscall.SIGUSR2)
}

// closeWindowProcess 请求窗口进程优雅关闭（SIGTERM）。
func closeWindowProcess(p *os.Process) error {
	return terminateProcess(p)
}
