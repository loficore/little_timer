//go:build windows

// Windows 平台的信号处理：只有 os.Interrupt（Ctrl+C）——
// syscall.SIGTERM 在 Windows 上不存在。
//
// 本文件不依赖 cgo / webview tag，`GOOS=windows go build ./internal/webview/`
// 就会编译到它（唯一入口 RunURL 在 stub 下返回错误，不会调用到这里）。

package webview

import (
	"os"
	"os/signal"
)

// installSignalTerminate 在收到 Ctrl+C（os.Interrupt）时请求主线程终止
// 窗口主循环。Windows 上这一步是强制的：Terminate 的实现是
// PostQuitMessage(0)，会投给调用线程的消息队列，必须经 Dispatch 投到
// 主线程（见 terminateOnMainThread）。返回的 stop 停止监听并等待处理
// goroutine 退出，必须在窗口销毁之前调用。
func installSignalTerminate(w windowControl) (stop func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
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
