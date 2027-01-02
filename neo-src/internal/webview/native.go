//go:build webview

// 原生 webview 实现 —— 仅在传入 `-tags webview` 时参与编译。
// 没有该 tag 时，`stub.go` 提供同名 `run()` / `runURL()` 函数并返回
// 友好错误，保证二进制仍能启动。

package webview

import (
	"fmt"
	"os"
	"runtime"

	"github.com/webview/webview_go"
)

// run 是 Run() 的原生实现：打开 appURL 的窗口。契约：不安装信号处理 ——
// 信号语义由调用方负责（cmd/server 的 serve 路径自己 signal.Notify）。
func run() error { return openWindow(appURL, nil) }

// runURL 是 RunURL(url) 的原生实现：打开 url 的窗口，并在收到
// SIGINT/SIGTERM（Windows 为 Ctrl+C / os.Interrupt）时经 Dispatch 在
// 主线程安全终止窗口；Linux 上收到 SIGUSR2 时经 Dispatch 在 GTK 主线程
// 调 gtk_window_present 把已有窗口带到前台（SIGUSR2 处理见 signals_unix.go）。
func runURL(url string) error { return openWindow(url, installSignalTerminate) }

// openWindow 创建窗口、导航到 url 并阻塞到窗口关闭。
//
// onReady 非 nil 时在窗口创建后、w.Run() 之前调用，其返回的 stop 在
// 窗口销毁前执行（defer 的 LIFO 顺序保证 stop 先于 Destroy）。
//
// 关于创建失败：vendored webview_go 的 NewWindow 永远返回非 nil 包装
// （webview_create 失败时内部句柄是 nullptr），且没有安全的可观测探针
// —— Window() 会解引用空句柄直接崩溃。因此这里只在创建前挡住最常见的
// 无显示环境（见 missingDisplay）；其余创建失败无法在触发前探测。
func openWindow(url string, onReady func(windowControl) (stop func())) error {
	if missingDisplay(runtime.GOOS, os.Getenv) {
		return fmt.Errorf("webview: 无可用的图形显示环境（DISPLAY 与 WAYLAND_DISPLAY 均未设置），无法创建窗口")
	}

	w := webview.New(devtoolsEnabled())
	defer w.Destroy()

	if onReady != nil {
		if stop := onReady(w); stop != nil {
			defer stop()
		}
	}

	if devtoolsEnabled() {
		fmt.Fprintln(os.Stderr, "webview: devtools 已开。远程 inspector 由 WEBKIT_INSPECTOR_SERVER 决定地址(默认无,右键页面 → Inspect Element)。")
		// Navigate 之前绑定:webview.h 的 bind 走 user script(init),新文档加载时自动重放,
		// 页面里的 cadence.js 因此一定能看到 window.ltProfLog。
		if err := w.Bind(profBindingName, func(msg string) error {
			return writeProfLine(os.Stderr, msg)
		}); err != nil {
			fmt.Fprintln(os.Stderr, "webview: ltProfLog 绑定失败,[CAD] 行只留在页面 console:", err)
		}
	}
	w.SetTitle(Title)
	w.SetSize(DefaultWidth, DefaultHeight, webview.HintNone)
	w.Navigate(url)
	w.Run()
	return nil
}
