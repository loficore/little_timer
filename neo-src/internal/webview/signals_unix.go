//go:build webview && !windows

// 非 Windows 平台的信号处理：SIGINT/SIGTERM 都触发窗口安全终止。
// Windows 的 syscall.SIGTERM 不存在，见 signals_windows.go。

package webview

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/webview/webview_go"
)

// installSignalTerminate 在收到 SIGINT/SIGTERM 时调用 w.Terminate()，
// 让阻塞中的 w.Run() 返回。返回的 stop 函数停止监听并等待处理 goroutine
// 退出 —— 必须在 w.Destroy() 之前调用（defer 的 LIFO 顺序天然满足）。
func installSignalTerminate(w webview.WebView) (stop func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		select {
		case <-ch:
			w.Terminate()
		case <-done:
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
		<-finished
	}
}
