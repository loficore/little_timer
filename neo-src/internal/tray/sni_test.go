package tray

import (
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// TestNewWithoutSessionBus：会话总线不可用或不存在时 New 立即返回 error，
// 不阻塞、不 panic。
func TestNewWithoutSessionBus(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/little-timer-test-bus")
	tr, err := New()
	if err == nil {
		tr.Close()
		t.Fatal("New() succeeded without a session bus")
	}
	if tr != nil {
		t.Fatalf("New() returned non-nil tray %v alongside error", tr)
	}
}

// testSessionBus 返回一个连到会话总线的连接；没有会话总线或没有
// StatusNotifierWatcher 时跳过测试（沙箱里没有 D-Bus）。
func testSessionBus(t *testing.T) *dbus.Conn {
	t.Helper()
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		t.Skipf("no D-Bus session bus: %v", err)
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		t.Skipf("cannot authenticate on session bus: %v", err)
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		t.Skipf("cannot say Hello on session bus: %v", err)
	}
	hasWatcher, err := nameHasOwner(conn, watcherBusName)
	if err != nil || !hasWatcher {
		_ = conn.Close()
		t.Skipf("no %s on session bus", watcherBusName)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// TestSNIRoundTrip 需要有会话总线 + StatusNotifierWatcher；沙箱里跳过。
func TestSNIRoundTrip(t *testing.T) {
	client := testSessionBus(t)

	tr, err := New()
	if err != nil {
		t.Fatalf("New() with watcher present: %v", err)
	}
	defer tr.Close()

	impl, ok := tr.(*sniTray)
	if !ok {
		t.Fatalf("tray is %T, want *sniTray", tr)
	}

	// SNI 属性：图标走 IconPixmap、IconName 为空、Menu 指向 /MenuBar。
	//
	// 不能把返回值 Store 进 map[string]dbus.Variant：godbus 的 Store 会把
	// 变体拆成泛型值再用 MakeVariant 重新包一遍，重算出的签名是解码后的
	// 泛型类型（aav / av），不是线上真实签名。直接读 Call body 里的变体
	// 才能断言线上的签名。
	call := client.Object(impl.name, sniPath).
		Call("org.freedesktop.DBus.Properties.GetAll", 0, sniInterface)
	if call.Err != nil {
		t.Fatalf("Properties.GetAll(%s): %v", sniInterface, call.Err)
	}
	props, ok := call.Body[0].(map[string]dbus.Variant)
	if !ok {
		t.Fatalf("Properties.GetAll(%s) body = %T, want map[string]dbus.Variant", sniInterface, call.Body[0])
	}
	if id, ok := props["Id"].Value().(string); !ok || id != trayItemID {
		t.Errorf("Id = %#v, want %q", props["Id"].Value(), trayItemID)
	}
	if name, ok := props["IconName"].Value().(string); !ok || name != "" {
		t.Errorf("IconName = %#v, want empty", props["IconName"].Value())
	}
	if got, ok := props["Menu"].Value().(dbus.ObjectPath); !ok || got != menuPath {
		t.Errorf("Menu = %#v, want %q", props["Menu"].Value(), menuPath)
	}
	if sig := props["IconPixmap"].Signature().String(); sig != "a(iiay)" {
		t.Errorf("IconPixmap signature = %q, want a(iiay)", sig)
	}
	if sig := props["ToolTip"].Signature().String(); sig != "(sa(iiay)ss)" {
		t.Errorf("ToolTip signature = %q, want (sa(iiay)ss)", sig)
	}

	// 激活回调。
	activated := make(chan struct{}, 1)
	tr.OnActivate(func() { activated <- struct{}{} })
	if err := client.Object(impl.name, sniPath).
		Call(sniInterface+".Activate", 0, int32(0), int32(0)).Err; err != nil {
		t.Fatalf("Activate: %v", err)
	}
	select {
	case <-activated:
	case <-time.After(2 * time.Second):
		t.Fatal("Activate did not invoke OnActivate callback")
	}

	// 菜单布局 + 点击事件。
	clicked := make(chan struct{}, 1)
	tr.SetItems([]Item{
		{Label: "打开界面"},
		{Label: "退出", Action: func() { clicked <- struct{}{} }},
	})

	var rev uint32
	var layout layoutItem
	if err := client.Object(impl.name, menuPath).
		Call(menuInterface+".GetLayout", 0, int32(0), int32(-1), []string{}).
		Store(&rev, &layout); err != nil {
		t.Fatalf("GetLayout: %v", err)
	}
	if rev == 0 || layout.ID != 0 || len(layout.Children) != 2 {
		t.Fatalf("GetLayout = rev %d, id %d, children %d; want rev>0, id 0, 2 children",
			rev, layout.ID, len(layout.Children))
	}
	if got := layout.Children[0].Value(); got == nil {
		t.Error("first layout child is nil")
	}

	// 订阅 LayoutUpdated：SetItems 会递增 revision 并广播。
	sigCh := make(chan *dbus.Signal, 8)
	client.Signal(sigCh)
	if err := client.AddMatchSignal(
		dbus.WithMatchObjectPath(menuPath),
		dbus.WithMatchInterface(menuInterface),
		dbus.WithMatchMember("LayoutUpdated"),
	); err != nil {
		t.Fatalf("AddMatchSignal: %v", err)
	}
	tr.SetItems([]Item{{Label: "打开界面"}, {Label: "退出", Action: func() { clicked <- struct{}{} }}})
	select {
	case sig := <-sigCh:
		if sig.Name != menuInterface+".LayoutUpdated" {
			t.Errorf("signal name = %q, want %s.LayoutUpdated", sig.Name, menuInterface)
		}
		if len(sig.Body) != 2 {
			t.Errorf("LayoutUpdated body len = %d, want 2", len(sig.Body))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no LayoutUpdated signal after SetItems")
	}

	if err := client.Object(impl.name, menuPath).
		Call(menuInterface+".Event", 0, int32(2), "clicked", dbus.MakeVariant(""), uint32(0)).Err; err != nil {
		t.Fatalf("Event: %v", err)
	}
	select {
	case <-clicked:
	case <-time.After(2 * time.Second):
		t.Fatal("Event(clicked) did not run menu item action")
	}
}
