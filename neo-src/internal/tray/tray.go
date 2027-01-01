// Package tray 提供核心进程内的托盘图标与菜单（纯 Go，不依赖 GTK/WebKit）。
//
// 托盘宿主不可用（例如 Linux 会话总线上没有 StatusNotifierWatcher、Windows
// Shell_NotifyIcon 失败）时 New 返回 error；调用方记日志后继续运行，不能阻塞
// 启动或退出。
package tray

// Item 是一个托盘菜单项。
//
// Checked 表示勾选状态：有勾选概念的平台按勾选项渲染，没有勾选语义的菜单项
// 保持 false 即可。
type Item struct {
	Label   string
	Action  func()
	Checked bool
}

// Tray 是平台无关的托盘接口。
type Tray interface {
	// SetItems 替换菜单项列表；可从任意 goroutine 调用，不得阻塞调用方。
	SetItems([]Item)
	// OnActivate 设置左键点击/激活回调（打开界面）。
	OnActivate(func())
	// Close 移除托盘图标并释放平台资源；可重复调用。
	Close()
}

// New 在当前平台创建托盘。宿主不可用时返回 (nil, err)，调用方记日志后继续。
func New() (Tray, error) {
	return newTray()
}
