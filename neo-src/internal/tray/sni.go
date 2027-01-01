package tray

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

const (
	sniInterface   = "org.kde.StatusNotifierItem"
	sniPath        = dbus.ObjectPath("/StatusNotifierItem")
	menuInterface  = "com.canonical.dbusmenu"
	menuPath       = dbus.ObjectPath("/MenuBar")
	watcherBusName = "org.kde.StatusNotifierWatcher"
	watcherPath    = dbus.ObjectPath("/StatusNotifierWatcher")

	trayItemID   = "little-timer"
	trayCategory = "ApplicationStatus"
	trayTitle    = "Little Timer"
	trayStatus   = "Active"

	// dbusCallTimeout 限制启动/关闭时的同步 D-Bus 调用：会话总线或托盘宿主
	// 卡住时不能让核心的启动/退出无限等。
	dbusCallTimeout = 2 * time.Second
)

// newSNITray 在会话总线上注册 StatusNotifierItem + dbusmenu 托盘。
//
// 任何一步失败都立即返回 error（调用方记日志后继续运行，不阻塞、不 panic）。
// 注册完成后的 D-Bus 活动（菜单布局变更通知）在 tray 自己的 goroutine 上做。
func newSNITray() (Tray, error) {
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return nil, fmt.Errorf("tray: connect session bus: %w", err)
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("tray: authenticate session bus: %w", err)
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("tray: hello session bus: %w", err)
	}

	hasWatcher, err := nameHasOwner(conn, watcherBusName)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("tray: query %s owner: %w", watcherBusName, err)
	}
	if !hasWatcher {
		_ = conn.Close()
		return nil, fmt.Errorf("tray: no %s on session bus", watcherBusName)
	}

	t := &sniTray{
		conn:   conn,
		emitCh: make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
	pixmaps := iconPixmaps()

	if err := conn.Export(&sniObject{t: t}, sniPath, sniInterface); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("tray: export %s: %w", sniInterface, err)
	}
	if _, err := prop.Export(conn, sniPath, map[string]map[string]*prop.Prop{
		sniInterface: {
			"Id":       {Value: trayItemID, Emit: prop.EmitConst},
			"Category": {Value: trayCategory, Emit: prop.EmitConst},
			"Status":   {Value: trayStatus, Emit: prop.EmitConst},
			"Title":    {Value: trayTitle, Emit: prop.EmitConst},
			"Menu":     {Value: menuPath, Emit: prop.EmitConst},
			// 图标走 IconPixmap（ARGB32），不靠 IconName 的主题缓存刷新。
			"IconName":   {Value: "", Emit: prop.EmitConst},
			"IconPixmap": {Value: pixmaps, Emit: prop.EmitConst},
			"ToolTip": {Value: sniToolTip{
				IconPixmap:  pixmaps,
				Title:       trayTitle,
				Description: trayTitle,
			}, Emit: prop.EmitConst},
			"ItemIsMenu": {Value: false, Emit: prop.EmitConst},
		},
	}); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("tray: export %s properties: %w", sniInterface, err)
	}

	if err := conn.Export(&menuObject{t: t}, menuPath, menuInterface); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("tray: export %s: %w", menuInterface, err)
	}
	if _, err := prop.Export(conn, menuPath, map[string]map[string]*prop.Prop{
		menuInterface: {
			"Version":       {Value: uint32(3), Emit: prop.EmitConst},
			"TextDirection": {Value: "ltr", Emit: prop.EmitConst},
			"Status":        {Value: "normal", Emit: prop.EmitConst},
			"IconThemePath": {Value: []string{}, Emit: prop.EmitConst},
		},
	}); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("tray: export %s properties: %w", menuInterface, err)
	}

	t.name = requestBusName(conn)

	ctx, cancel := context.WithTimeout(context.Background(), dbusCallTimeout)
	call := conn.Object(watcherBusName, watcherPath).CallWithContext(
		ctx, "org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, t.name)
	cancel()
	if call.Err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("tray: register with %s: %w", watcherBusName, call.Err)
	}

	go t.emitLoop()
	return t, nil
}

// nameHasOwner 查会话总线上的总线名是否有人持有（带超时）。
func nameHasOwner(conn *dbus.Conn, name string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dbusCallTimeout)
	defer cancel()
	call := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, name)
	if call.Err != nil {
		return false, call.Err
	}
	var has bool
	if err := call.Store(&has); err != nil {
		return false, err
	}
	return has, nil
}

// requestBusName 申请 org.kde.StatusNotifierItem-<pid>-1 这个名字；拿不到
// 就退回连接的唯一名。返回用于 RegisterStatusNotifierItem 的总线名。
func requestBusName(conn *dbus.Conn) string {
	name := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	var reply uint32
	ctx, cancel := context.WithTimeout(context.Background(), dbusCallTimeout)
	call := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.RequestName", 0,
		name, uint32(dbus.NameFlagDoNotQueue))
	cancel()
	if call.Err == nil && call.Store(&reply) == nil &&
		dbus.RequestNameReply(reply) == dbus.RequestNameReplyPrimaryOwner {
		return name
	}
	if names := conn.Names(); len(names) > 0 {
		return names[0]
	}
	return name
}

// sniTray 是 Linux 托盘实现（SNI + dbusmenu）。
type sniTray struct {
	conn *dbus.Conn
	name string

	mu         sync.Mutex
	items      []Item
	onActivate func()
	revision   uint32
	closed     bool

	// emitCh 通知 emitLoop 发出 LayoutUpdated；容量 1、非阻塞写，SetItems
	// 永远不碰总线、不阻塞调用方。
	emitCh chan struct{}
	done   chan struct{}

	closeOnce sync.Once
}

func (t *sniTray) SetItems(items []Item) {
	copied := make([]Item, len(items))
	copy(copied, items)
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.items = copied
	t.revision++
	t.mu.Unlock()
	select {
	case t.emitCh <- struct{}{}:
	default:
	}
}

func (t *sniTray) OnActivate(fn func()) {
	t.mu.Lock()
	t.onActivate = fn
	t.mu.Unlock()
}

func (t *sniTray) Close() {
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		t.items = nil
		t.onActivate = nil
		t.mu.Unlock()
		close(t.done)

		if t.name != "" && !strings.HasPrefix(t.name, ":") {
			ctx, cancel := context.WithTimeout(context.Background(), dbusCallTimeout)
			_ = t.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.ReleaseName", 0, t.name).Err
			cancel()
		}
		_ = t.conn.Close()
	})
}

func (t *sniTray) snapshot() ([]Item, uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	items := make([]Item, len(t.items))
	copy(items, t.items)
	return items, t.revision
}

func (t *sniTray) activate() {
	t.mu.Lock()
	fn := t.onActivate
	t.mu.Unlock()
	if fn != nil {
		go fn()
	}
}

// emitLoop 是托盘自己的 D-Bus goroutine：先广播初始信号，之后把 SetItems
// 的变更转成 LayoutUpdated。
func (t *sniTray) emitLoop() {
	_ = t.conn.Emit(sniPath, sniInterface+".NewIcon")
	_ = t.conn.Emit(sniPath, sniInterface+".NewStatus", trayStatus)
	_, rev := t.snapshot()
	_ = t.conn.Emit(menuPath, menuInterface+".LayoutUpdated", rev, int32(0))

	for {
		select {
		case <-t.done:
			return
		case <-t.emitCh:
			_, rev := t.snapshot()
			if err := t.conn.Emit(menuPath, menuInterface+".LayoutUpdated", rev, int32(0)); err != nil {
				return
			}
		}
	}
}

// sniToolTip 是 SNI 的 ToolTip 属性结构 (sa(iiay)ss)。
type sniToolTip struct {
	IconName    string
	IconPixmap  []iconPixmap
	Title       string
	Description string
}

// sniObject 导出 org.kde.StatusNotifierItem 的方法。
type sniObject struct{ t *sniTray }

func (o *sniObject) Activate(x, y int32) *dbus.Error {
	o.t.activate()
	return nil
}

func (o *sniObject) SecondaryActivate(x, y int32) *dbus.Error {
	o.t.activate()
	return nil
}

func (o *sniObject) ContextMenu(x, y int32) *dbus.Error { return nil }

// layoutItem 是 dbusmenu 的布局节点结构 (ia{sv}av)。
//
// 字段必须导出：godbus 通过反射从导出字段生成 D-Bus 结构签名。
type layoutItem struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

// menuLayout 把菜单项列表转成 GetLayout 的返回值
// []interface{}{revision, layoutItem}（root id 0，子项 id 从 1 递增）。
func menuLayout(items []Item, revision uint32) []interface{} {
	children := make([]dbus.Variant, 0, len(items))
	for i, item := range items {
		children = append(children, dbus.MakeVariant(menuItemLayout(int32(i+1), item)))
	}
	root := layoutItem{
		ID: 0,
		Props: map[string]dbus.Variant{
			"children-display": dbus.MakeVariant("submenu"),
		},
		Children: children,
	}
	return []interface{}{revision, root}
}

func menuItemLayout(id int32, item Item) layoutItem {
	props := map[string]dbus.Variant{
		"label":        dbus.MakeVariant(item.Label),
		"enabled":      dbus.MakeVariant(true),
		"visible":      dbus.MakeVariant(true),
		"toggle-state": dbus.MakeVariant(int32(0)),
	}
	if item.Checked {
		props["toggle-state"] = dbus.MakeVariant(int32(1))
		props["toggle-type"] = dbus.MakeVariant("checkmark")
	}
	return layoutItem{
		ID:       id,
		Props:    props,
		Children: []dbus.Variant{},
	}
}

func findLayoutItem(node layoutItem, id int32) (layoutItem, bool) {
	if node.ID == id {
		return node, true
	}
	for _, child := range node.Children {
		item, ok := child.Value().(layoutItem)
		if !ok {
			continue
		}
		if found, ok := findLayoutItem(item, id); ok {
			return found, true
		}
	}
	return layoutItem{}, false
}

// groupProperty 是 GetGroupProperties 的返回项 (ia{sv})。
type groupProperty struct {
	ID    int32
	Props map[string]dbus.Variant
}

// menuEvent 是 EventGroup 的输入项 (isvu)。
type menuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

// menuObject 导出 com.canonical.dbusmenu 的方法。
type menuObject struct{ t *sniTray }

func (o *menuObject) GetLayout(parentID, recursionDepth int32, propertyNames []string) (uint32, layoutItem, *dbus.Error) {
	items, rev := o.t.snapshot()
	out := menuLayout(items, rev)
	root := out[1].(layoutItem)

	node := root
	if parentID != 0 {
		child, ok := findLayoutItem(root, parentID)
		if !ok {
			return rev, layoutItem{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs",
				[]any{fmt.Sprintf("unknown menu item id %d", parentID)})
		}
		node = child
	}
	if recursionDepth == 0 {
		node.Children = nil
	}
	return rev, node, nil
}

func (o *menuObject) GetGroupProperties(ids []int32, propertyNames []string) ([]groupProperty, *dbus.Error) {
	items, rev := o.t.snapshot()
	root := menuLayout(items, rev)[1].(layoutItem)
	if len(ids) == 0 {
		out := []groupProperty{{ID: root.ID, Props: root.Props}}
		for _, child := range root.Children {
			if node, ok := child.Value().(layoutItem); ok {
				out = append(out, groupProperty{ID: node.ID, Props: node.Props})
			}
		}
		return out, nil
	}
	var out []groupProperty
	for _, id := range ids {
		if node, ok := findLayoutItem(root, id); ok {
			out = append(out, groupProperty{ID: node.ID, Props: node.Props})
		}
	}
	return out, nil
}

func (o *menuObject) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	items, rev := o.t.snapshot()
	root := menuLayout(items, rev)[1].(layoutItem)
	node, ok := findLayoutItem(root, id)
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs",
			[]any{fmt.Sprintf("unknown menu item id %d", id)})
	}
	v, ok := node.Props[name]
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs",
			[]any{fmt.Sprintf("unknown property %q", name)})
	}
	return v, nil
}

func (o *menuObject) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	items, _ := o.t.snapshot()
	if id < 1 || int(id) > len(items) {
		return nil
	}
	if fn := items[id-1].Action; fn != nil {
		go fn()
	}
	return nil
}

func (o *menuObject) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	var idErrors []int32
	for _, ev := range events {
		if ev.EventID == "clicked" {
			if err := o.Event(ev.ID, ev.EventID, ev.Data, ev.Timestamp); err != nil {
				idErrors = append(idErrors, ev.ID)
			}
		}
	}
	return idErrors, nil
}

func (o *menuObject) AboutToShow(id int32) (bool, *dbus.Error) { return false, nil }

func (o *menuObject) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return nil, nil, nil
}
