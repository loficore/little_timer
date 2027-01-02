//go:build webview && linux

// Linux 上的窗口激活：在 GTK 主线程调用 gtk_window_present 把窗口带到
// 前台。只在带 `-tags webview` 的 Linux 构建里参与编译（需要 gtk+-3.0 的
// 头文件与 cgo），与 signals_unix.go 的 cgo-free 信号逻辑分开，未带
// webview tag 的构建不会碰 cgo。

package webview

/*
#cgo pkg-config: gtk+-3.0
#include <gtk/gtk.h>

// GTK_WINDOW 是带类型检查的宏转换，cgo 不能直接调宏；包一层 C 函数。
static void lt_gtk_window_present(void *raw) {
	if (raw == NULL) {
		return;
	}
	gtk_window_present(GTK_WINDOW(raw));
}
*/
import "C"

import "unsafe"

// windowHandle 是能给出原生窗口句柄的窗口；webview.WebView 满足
// （Linux 后端返回 GtkWindow*）。
type windowHandle interface {
	Window() unsafe.Pointer
}

// windowPresent 返回在主线程把 GTK 窗口带到前台的回调（由
// presentOnMainThread 经 Dispatch 排到 GTK 主线程执行）。
func windowPresent(w windowControl) func() {
	h, ok := w.(windowHandle)
	if !ok {
		return nil
	}
	return func() {
		ptr := h.Window()
		if ptr == nil {
			return
		}
		C.lt_gtk_window_present(ptr)
	}
}
