//go:build windows

package tray

// newTray 在 Windows 上走 Shell_NotifyIcon（message-only 窗口 + 专用消息循环
// 线程）；失败时返回 error，调用方记日志后继续运行。
func newTray() (Tray, error) {
	return newWin32Tray()
}
