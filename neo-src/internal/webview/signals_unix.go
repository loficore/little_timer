//go:build !windows

// 非 Windows 平台的信号处理：
//
//   - SIGINT/SIGTERM 触发窗口主循环安全终止（窗口进程退出）；
//   - SIGUSR2 触发「把已有窗口带到前台」（核心进程的 Activate() 发来的
//     激活请求）。
//
// 这里用 SIGUSR2 而不是 SIGUSR1：WebKitGTK 的 JavaScriptCore 在 Linux 上
// 默认用 SIGUSR1 做 GC 线程暂停（JSC_SIGNAL_FOR_GC 的默认值）。窗口进程
// 把 SIGUSR1 交给 Go 处理会顶掉 JSC 的处理器，JSC 一触发 GC 就 SEGV。
//
// Windows 没有 syscall.SIGTERM/SIGUSR2，见 signals_windows.go；Windows 的
// 激活走核心侧 FindWindowW，不需要窗口进程响应信号。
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

// presentWindowFn 返回「把窗口带到前台」的主线程回调（平台实现见
// present_linux.go；无 webview / 非 Linux 构建由 present_noop.go 返回 nil）。
// 变量形式便于在无 webview 依赖的测试构建里注入假实现。
var presentWindowFn = windowPresent

// installSignalTerminate 处理窗口进程收到的信号：
//
//   - SIGUSR2 → 经 Dispatch 在主线程把窗口带到前台（presentOnMainThread），
//     窗口继续运行；
//   - SIGINT/SIGTERM → 经 Dispatch 在主线程终止窗口主循环（见
//     terminateOnMainThread 为何不能直接调 Terminate）。
//
// 返回的 stop 停止监听并等待处理 goroutine 退出 —— 必须在窗口销毁之前
// 调用（defer 的 LIFO 顺序天然满足）。
func installSignalTerminate(w windowControl) (stop func()) {
	present := presentWindowFn(w)
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM, syscall.SIGUSR2)
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			select {
			case sig := <-ch:
				if sig == syscall.SIGUSR2 {
					presentOnMainThread(w, present)
					continue
				}
				terminateOnMainThread(w)
				return
			case <-done:
				return
			}
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
		<-finished
	}
}
