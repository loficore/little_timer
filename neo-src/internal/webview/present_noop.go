//go:build !webview || !linux

// 非 Linux 平台或未带 `-tags webview` 的构建：没有 GTK 窗口可 present，
// 收到 SIGUSR2 时不做事。Windows 的激活由核心侧 FindWindowW +
// SetForegroundWindow 完成（窗口进程不响应信号）。

package webview

// windowPresent 返回 nil（无操作）。
func windowPresent(windowControl) func() { return nil }
