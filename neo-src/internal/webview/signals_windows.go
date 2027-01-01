//go:build webview && windows

// Windows 平台只有 os.Interrupt（syscall.SIGTERM 不存在）。

package webview

import (
	"os"
	"os/signal"

	"github.com/webview/webview_go"
)

// installSignalTerminate 在收到 Ctrl+C 时调用 w.Terminate()，让阻塞中的
// w.Run() 返回。返回的 stop 函数停止监听并等待处理 goroutine 退出。
func installSignalTerminate(w webview.WebView) (stop func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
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
