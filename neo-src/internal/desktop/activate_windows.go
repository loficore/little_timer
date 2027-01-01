//go:build windows

// Windows 平台的窗口激活与优雅关闭：不靠进程信号，按窗口标题找顶层窗口
// 发窗口消息。
//
// 只用 golang.org/x/sys/windows（不引入 cgo / 新依赖）；x/sys/windows 没有
// 暴露 FindWindowW / ShowWindow / SetForegroundWindow / PostMessageW 的
// 包装，这里用 windows.NewLazySystemDLL 取 user32 的过程地址。

package desktop

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// wmClose 是 WM_CLOSE 窗口消息。
const wmClose = 0x0010

var (
	user32DLL               = windows.NewLazySystemDLL("user32.dll")
	procFindWindowW         = user32DLL.NewProc("FindWindowW")
	procShowWindow          = user32DLL.NewProc("ShowWindow")
	procSetForegroundWindow = user32DLL.NewProc("SetForegroundWindow")
	procPostMessageW        = user32DLL.NewProc("PostMessageW")
)

// findWindowByTitle 按窗口标题找顶层窗口；找不到返回 error。
func findWindowByTitle(title string) (windows.HWND, error) {
	titlePtr, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return 0, err
	}
	r, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if r == 0 {
		return 0, fmt.Errorf("desktop: window %q not found", title)
	}
	return windows.HWND(r), nil
}

// activateProcess 激活已有窗口：恢复（若最小化）并带到前台。
//
// 窗口按标题查找，进程句柄参数这里用不上（保留签名与 execProcess.Activate
// 的平台接口对齐）。
func activateProcess(_ *os.Process) error {
	hwnd, err := findWindowByTitle(windowTitle)
	if err != nil {
		return err
	}
	// ShowWindow 返回「窗口之前是否可见」，最小化的隐藏窗口返回 0 属正常，
	// 不当作错误。
	procShowWindow.Call(uintptr(hwnd), windows.SW_RESTORE)
	procSetForegroundWindow.Call(uintptr(hwnd))
	return nil
}

// closeWindowProcess 请求窗口优雅关闭：PostMessage(WM_CLOSE)；找不到窗口
// 或消息投递失败时回落到 Kill，保证窗口进程不残留。
func closeWindowProcess(p *os.Process) error {
	hwnd, err := findWindowByTitle(windowTitle)
	if err == nil {
		if r, _, _ := procPostMessageW.Call(uintptr(hwnd), wmClose, 0, 0); r != 0 {
			return nil
		}
	}
	return terminateProcess(p)
}
