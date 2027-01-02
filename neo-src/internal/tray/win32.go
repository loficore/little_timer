//go:build windows

// Windows 托盘后端：Shell_NotifyIconW + message-only 窗口 + 专用消息循环线程。
//
// 只用 golang.org/x/sys/windows（NewLazySystemDLL 取 user32/gdi32/shell32 的
// 过程地址），不引入 cgo 或新依赖。所有窗口/图标/菜单的 Win32 调用都在
// runtime.LockOSThread 锁定的消息循环 goroutine 上；SetItems / OnActivate 只
// 更新受互斥量保护的 Go 状态，Close 通过 PostMessage 通知消息线程收尾。

package tray

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 窗口消息与托盘通知常量。
const (
	wmDestroy = 0x0002
	wmClose   = 0x0010
	wmNull    = 0x0000
	wmApp     = 0x8000

	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205

	// wmTrayCallback 是 Shell_NotifyIcon 的回调消息（WM_APP+1）。
	wmTrayCallback = wmApp + 1

	nimAdd    = 0x00000000
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100

	dibRGBColors = 0
	biRGB        = 0

	trayWindowClass = "LittleTimerTrayWindow"
	winTrayTip      = "Little Timer"
)

// hwndMessage 是 HWND_MESSAGE = (HWND)-3：message-only 窗口的父句柄。
var hwndMessage = windows.HWND(^uintptr(2))

var (
	user32DLL   = windows.NewLazySystemDLL("user32.dll")
	gdi32DLL    = windows.NewLazySystemDLL("gdi32.dll")
	shell32DLL  = windows.NewLazySystemDLL("shell32.dll")
	kernel32DLL = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW    = user32DLL.NewProc("RegisterClassExW")
	procUnregisterClassW    = user32DLL.NewProc("UnregisterClassW")
	procCreateWindowExW     = user32DLL.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32DLL.NewProc("DefWindowProcW")
	procGetMessageW         = user32DLL.NewProc("GetMessageW")
	procTranslateMessage    = user32DLL.NewProc("TranslateMessage")
	procDispatchMessageW    = user32DLL.NewProc("DispatchMessageW")
	procPostMessageW        = user32DLL.NewProc("PostMessageW")
	procPostQuitMessage     = user32DLL.NewProc("PostQuitMessage")
	procDestroyWindow       = user32DLL.NewProc("DestroyWindow")
	procCreatePopupMenu     = user32DLL.NewProc("CreatePopupMenu")
	procInsertMenuItemW     = user32DLL.NewProc("InsertMenuItemW")
	procDestroyMenu         = user32DLL.NewProc("DestroyMenu")
	procSetForegroundWindow = user32DLL.NewProc("SetForegroundWindow")
	procTrackPopupMenuEx    = user32DLL.NewProc("TrackPopupMenuEx")
	procGetCursorPos        = user32DLL.NewProc("GetCursorPos")
	procCreateIconIndirect  = user32DLL.NewProc("CreateIconIndirect")
	procDestroyIcon         = user32DLL.NewProc("DestroyIcon")

	procCreateDIBSection = gdi32DLL.NewProc("CreateDIBSection")
	procCreateBitmap     = gdi32DLL.NewProc("CreateBitmap")
	procDeleteObject     = gdi32DLL.NewProc("DeleteObject")

	procShellNotifyIconW = shell32DLL.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW = kernel32DLL.NewProc("GetModuleHandleW")
)

// win32Trays 把窗口句柄映射回 Go 侧的托盘对象，供窗口过程回调使用。
var win32Trays sync.Map // uintptr(hwnd) -> *win32Tray

type win32Tray struct {
	mu         sync.Mutex
	items      []Item
	onActivate func()
	closed     bool

	// 以下字段只在消息循环线程上读写。
	hwnd      windows.HWND
	hicon     windows.Handle
	className *uint16
	hInstance uintptr
	nid       notifyIconDataW

	ready     chan error
	done      chan struct{}
	closeOnce sync.Once
	shutOnce  sync.Once
}

// newWin32Tray 启动托盘：消息循环 goroutine 完成窗口/图标/Shell_NotifyIcon
// 注册后通过 ready 返回错误（失败时调用方降级为「无托盘照常常驻」）。
func newWin32Tray() (Tray, error) {
	t := &win32Tray{
		ready: make(chan error, 1),
		done:  make(chan struct{}),
	}
	go t.messageLoop()
	if err := <-t.ready; err != nil {
		<-t.done
		return nil, err
	}
	return t, nil
}

// SetItems 替换菜单项列表。可从任意 goroutine 调用，不直接碰 Win32 API：
// 弹出菜单在右键时从快照现建，因此这里只更新受锁保护的 Go 状态。
func (t *win32Tray) SetItems(items []Item) {
	copied := make([]Item, len(items))
	copy(copied, items)
	t.mu.Lock()
	if !t.closed {
		t.items = copied
	}
	t.mu.Unlock()
}

// OnActivate 设置左键激活回调；可从任意 goroutine 调用。
func (t *win32Tray) OnActivate(fn func()) {
	t.mu.Lock()
	if !t.closed {
		t.onActivate = fn
	}
	t.mu.Unlock()
}

// Close 移除托盘图标并结束消息循环；可重复调用。
func (t *win32Tray) Close() {
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		t.items = nil
		t.onActivate = nil
		t.mu.Unlock()

		// 通知消息循环线程收尾（NIM_DELETE + DestroyWindow + WM_QUIT）。
		// hwnd 在 newWin32Tray 返回前就已写好（经 ready channel 同步）。
		if t.hwnd != 0 {
			procPostMessageW.Call(uintptr(t.hwnd), wmClose, 0, 0)
		}
		<-t.done
	})
}

// messageLoop 是锁定在专用 OS 线程上的窗口线程：建窗口、加托盘图标、泵消息。
func (t *win32Tray) messageLoop() {
	runtime.LockOSThread()
	defer close(t.done)

	if err := t.setup(); err != nil {
		t.ready <- err
		runtime.UnlockOSThread()
		return
	}
	t.ready <- nil

	var msg msgW
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 { // 0 = WM_QUIT，-1 = 错误
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	// 正常路径里 WM_CLOSE 已经清过图标和窗口；这里兜底（幂等）。
	t.shutdown()
	if t.hwnd != 0 {
		if _, ok := win32Trays.Load(uintptr(t.hwnd)); ok {
			win32Trays.Delete(uintptr(t.hwnd))
			procDestroyWindow.Call(uintptr(t.hwnd))
		}
	}
	runtime.UnlockOSThread()
}

// setup 在消息循环线程上注册窗口类、创建 message-only 窗口、造 HICON 并
// 调 Shell_NotifyIconW(NIM_ADD)。
func (t *win32Tray) setup() error {
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	t.hInstance = hInstance

	className, err := windows.UTF16PtrFromString(trayWindowClass)
	if err != nil {
		return fmt.Errorf("tray: encode window class name: %w", err)
	}
	t.className = className

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   windows.NewCallback(wndProc),
		hInstance:     windows.Handle(hInstance),
		lpszClassName: className,
	}
	atom, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 && !errors.Is(callErr, windows.ERROR_CLASS_ALREADY_EXISTS) {
		return fmt.Errorf("tray: RegisterClassExW: %w", callErr)
	}

	hwnd, _, callErr := procCreateWindowExW.Call(
		0,                                  // dwExStyle
		uintptr(unsafe.Pointer(className)), // lpClassName
		uintptr(unsafe.Pointer(className)), // lpWindowName
		0,                                  // dwStyle
		0, 0, 0, 0,                         // x, y, w, h
		uintptr(hwndMessage), // hWndParent = HWND_MESSAGE
		0,                    // hMenu
		hInstance,            // hInstance
		0,                    // lpParam
	)
	if hwnd == 0 {
		return fmt.Errorf("tray: CreateWindowExW: %w", callErr)
	}
	t.hwnd = windows.HWND(hwnd)
	win32Trays.Store(hwnd, t)

	hicon, err := createHICON()
	if err != nil {
		win32Trays.Delete(hwnd)
		procDestroyWindow.Call(hwnd)
		t.hwnd = 0
		return err
	}
	t.hicon = hicon

	nid := notifyIconDataW{
		cbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:             t.hwnd,
		uID:              1,
		uFlags:           nifMessage | nifIcon | nifTip,
		uCallbackMessage: wmTrayCallback,
		hIcon:            hicon,
	}
	tip, err := windows.UTF16FromString(winTrayTip)
	if err != nil {
		t.shutdown()
		win32Trays.Delete(hwnd)
		procDestroyWindow.Call(hwnd)
		t.hwnd = 0
		return fmt.Errorf("tray: encode tooltip: %w", err)
	}
	copy(nid.szTip[:], tip) // 超出 128 个 UTF-16 单元的部分截断

	ok, _, callErr := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if ok == 0 {
		t.shutdown()
		win32Trays.Delete(hwnd)
		procDestroyWindow.Call(hwnd)
		t.hwnd = 0
		return fmt.Errorf("tray: Shell_NotifyIconW(NIM_ADD): %w", callErr)
	}
	t.nid = nid
	return nil
}

// shutdown 删除托盘图标并销毁 HICON；只在消息循环线程上调用，可重复调用。
func (t *win32Tray) shutdown() {
	t.shutOnce.Do(func() {
		if t.nid.hWnd != 0 {
			_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&t.nid)))
			t.nid.hWnd = 0
		}
		if t.hicon != 0 {
			procDestroyIcon.Call(uintptr(t.hicon))
			t.hicon = 0
		}
	})
}

// wndProc 是托盘窗口的窗口过程（只在消息循环线程上被调用）。
func wndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	switch uint32(message) {
	case wmTrayCallback:
		if v, ok := win32Trays.Load(hwnd); ok {
			v.(*win32Tray).handleCallback(uint32(lParam) & 0xFFFF)
		}
		return 0
	case wmClose:
		if v, ok := win32Trays.Load(hwnd); ok {
			v.(*win32Tray).shutdown()
			win32Trays.Delete(hwnd)
		}
		procDestroyWindow.Call(hwnd) // → WM_DESTROY → PostQuitMessage
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return r
}

// handleCallback 处理 Shell_NotifyIcon 回调（经典版本：lParam 低字是鼠标消息）。
func (t *win32Tray) handleCallback(mouseMsg uint32) {
	switch mouseMsg {
	case wmLButtonUp, wmLButtonDblClk:
		t.mu.Lock()
		fn := t.onActivate
		t.mu.Unlock()
		if fn != nil {
			go fn() // 不在消息线程上执行回调
		}
	case wmRButtonUp:
		t.showMenu()
	}
}

// showMenu 在光标处弹出托盘菜单；只在消息循环线程上调用。
func (t *win32Tray) showMenu() {
	t.mu.Lock()
	items := make([]Item, len(t.items))
	copy(items, t.items)
	t.mu.Unlock()
	if len(items) == 0 {
		return
	}

	hmenu, _, _ := procCreatePopupMenu.Call()
	if hmenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hmenu)

	for i, spec := range windowsMenuSpecs(items) {
		label, err := windows.UTF16PtrFromString(spec.Label)
		if err != nil {
			continue
		}
		mii := menuItemInfoW{
			cbSize:     uint32(unsafe.Sizeof(menuItemInfoW{})),
			fMask:      spec.Mask,
			fType:      spec.Type,
			fState:     spec.State,
			wID:        spec.ID,
			dwTypeData: label, // cch = 0：以 NUL 结尾的字符串
		}
		procInsertMenuItemW.Call(hmenu, uintptr(i), 1 /* fByPosition */, uintptr(unsafe.Pointer(&mii)))
	}

	var pt pointW
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))

	hwnd := uintptr(t.hwnd)
	// Win32 经典坑：不先把窗口设成前台，点菜单外面时菜单不会关闭；
	// 弹完补一条 WM_NULL 让菜单退出过程干净。
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenuEx.Call(
		hmenu,
		tpmReturnCmd|tpmRightButton,
		uintptr(pt.x), uintptr(pt.y),
		hwnd,
		0, // lptpm
	)
	procPostMessageW.Call(hwnd, wmNull, 0, 0)

	if cmd == 0 {
		return
	}
	if item, ok := menuItemByID(items, uint32(cmd)); ok && item.Action != nil {
		go item.Action() // 不在消息线程上执行菜单动作
	}
}

// createHICON 用 icon.go 的 ARGB 位图造一个 32bpp HICON：CreateDIBSection 填
// 像素（BGRA，alpha 预乘）+ CreateBitmap 造掩码 + CreateIconIndirect。
func createHICON() (windows.Handle, error) {
	pixmaps := iconPixmaps()
	if len(pixmaps) == 0 || pixmaps[0].Width <= 0 || pixmaps[0].Height <= 0 {
		return 0, errors.New("tray: decode embedded icon PNG failed")
	}
	p := pixmaps[0]
	w, h := int(p.Width), int(p.Height)
	if len(p.Pixels) != w*h*4 {
		return 0, fmt.Errorf("tray: icon pixel buffer has %d bytes, want %d", len(p.Pixels), w*h*4)
	}

	var bmi bitmapInfo
	bmi.bmiHeader = bitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:       int32(w),
		biHeight:      -int32(h), // 负高度 = top-down DIB，字节序与 iconPixmaps 一致
		biPlanes:      1,
		biBitCount:    32,
		biCompression: biRGB,
	}
	var bits unsafe.Pointer
	hbmColor, _, callErr := procCreateDIBSection.Call(
		0, // hdc：屏幕 DC
		uintptr(unsafe.Pointer(&bmi)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hbmColor == 0 || bits == nil {
		return 0, fmt.Errorf("tray: CreateDIBSection: %w", callErr)
	}
	defer procDeleteObject.Call(hbmColor)

	dst := unsafe.Slice((*byte)(bits), w*h*4)
	for i := 0; i < w*h; i++ {
		a := p.Pixels[i*4]
		r := p.Pixels[i*4+1]
		g := p.Pixels[i*4+2]
		b := p.Pixels[i*4+3]
		// 图标位图用预乘 alpha 的 BGRA（A,R,G,B → B,G,R,A）。
		dst[i*4] = byte(uint16(b) * uint16(a) / 255)
		dst[i*4+1] = byte(uint16(g) * uint16(a) / 255)
		dst[i*4+2] = byte(uint16(r) * uint16(a) / 255)
		dst[i*4+3] = a
	}

	hbmMask, _, maskErr := procCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, 0)
	if hbmMask == 0 {
		return 0, fmt.Errorf("tray: CreateBitmap: %w", maskErr)
	}
	defer procDeleteObject.Call(hbmMask)

	info := iconInfo{
		fIcon:    1, // TRUE = 图标（而不是光标）
		hbmMask:  windows.Handle(hbmMask),
		hbmColor: windows.Handle(hbmColor),
	}
	hicon, _, iconErr := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&info)))
	if hicon == 0 {
		return 0, fmt.Errorf("tray: CreateIconIndirect: %w", iconErr)
	}
	return windows.Handle(hicon), nil
}

// 以下结构体逐字段对齐 Win32 ABI（见各字段旁的 Win32 定义）。

// wndClassExW 对应 WNDCLASSEXW。
type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

// msgW 对应 MSG。
type msgW struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      pointW
}

// pointW 对应 POINT。
type pointW struct {
	x int32
	y int32
}

// notifyIconDataW 对应 NOTIFYICONDATAW（Vista+ 布局，含 balloon/GUID 字段）。
type notifyIconDataW struct {
	cbSize           uint32
	hWnd             windows.HWND
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            windows.Handle
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     windows.Handle
}

// menuItemInfoW 对应 MENUITEMINFOW。
type menuItemInfoW struct {
	cbSize        uint32
	fMask         uint32
	fType         uint32
	fState        uint32
	wID           uint32
	hSubMenu      uintptr
	hbmpChecked   uintptr
	hbmpUnchecked uintptr
	dwItemData    uintptr
	dwTypeData    *uint16
	cch           uint32
	hbmpItem      uintptr
}

// bitmapInfoHeader 对应 BITMAPINFOHEADER。
type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

// bitmapInfo 对应 BITMAPINFO（32bpp BI_RGB 不需要调色板，留 1 项占位）。
type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [1]uint32
}

// iconInfo 对应 ICONINFO。
type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  windows.Handle
	hbmColor windows.Handle
}
