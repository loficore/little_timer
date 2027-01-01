//go:build !windows

// 非 Windows 平台的信号处理：SIGINT/SIGTERM 触发窗口主循环安全终止。
// Windows 没有 syscall.SIGTERM，见 signals_windows.go。
//
// 本文件不依赖 cgo / webview tag，因此未带 `-tags webview` 的构建也会
// 编译它（唯一入口 RunURL 在 stub 下返回错误，不会调用到这里），也让
// 信号路径可以在普通 `go test` 里用假 windowControl 验证。

package webview

import (
	"os"
	"os/signal"
	"syscall"
)

// installSignalTerminate 在收到 SIGINT/SIGTERM 时请求主线程终止窗口
// 主循环（见 terminateOnMainThread 为何不能直接调 Terminate）。返回的
// stop 停止监听并等待处理 goroutine 退出 —— 必须在窗口销毁之前调用
// （defer 的 LIFO 顺序天然满足）。
func installSignalTerminate(w windowControl) (stop func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		select {
		case <-ch:
			terminateOnMainThread(w)
		case <-done:
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
		<-finished
	}
}
