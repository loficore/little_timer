//go:build !windows

// 非 Windows 平台的窗口激活与优雅关闭：给窗口子进程发信号，窗口进程侧在
// internal/webview/signals_unix.go 里处理（SIGUSR1 → gtk_window_present；
// SIGTERM → 安全终止窗口主循环）。

package desktop

import (
	"os"
	"syscall"
)

// activateProcess 请求已有窗口把窗口带到前台（SIGUSR1）。
func activateProcess(p *os.Process) error {
	return p.Signal(syscall.SIGUSR1)
}

// closeWindowProcess 请求窗口进程优雅关闭（SIGTERM）。
func closeWindowProcess(p *os.Process) error {
	return terminateProcess(p)
}
