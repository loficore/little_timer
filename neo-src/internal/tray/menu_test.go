package tray

import (
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestMenuLayout(t *testing.T) {
	items := []Item{
		{Label: "打开界面"},
		{Label: "进入轻量模式", Checked: true},
		{Label: "退出"},
	}

	out := menuLayout(items, 7)
	if len(out) != 2 {
		t.Fatalf("menuLayout returned %d values, want 2 (revision, layout)", len(out))
	}
	rev, ok := out[0].(uint32)
	if !ok || rev != 7 {
		t.Fatalf("revision = %#v, want uint32(7)", out[0])
	}
	root, ok := out[1].(layoutItem)
	if !ok {
		t.Fatalf("layout = %T, want layoutItem", out[1])
	}
	if root.ID != 0 {
		t.Errorf("root id = %d, want 0", root.ID)
	}
	if len(root.Children) != len(items) {
		t.Fatalf("root children = %d, want %d", len(root.Children), len(items))
	}
	for i, item := range items {
		node, ok := root.Children[i].Value().(layoutItem)
		if !ok {
			t.Fatalf("child %d is %T, want layoutItem", i, root.Children[i].Value())
		}
		if node.ID != int32(i+1) {
			t.Errorf("child %d id = %d, want %d", i, node.ID, i+1)
		}
		if got := node.Props["label"].Value(); got != item.Label {
			t.Errorf("child %d label = %#v, want %q", i, got, item.Label)
		}
		wantState := int32(0)
		if item.Checked {
			wantState = 1
		}
		if got := node.Props["toggle-state"].Value(); got != wantState {
			t.Errorf("child %d toggle-state = %#v, want %d", i, got, wantState)
		}
		_, hasToggleType := node.Props["toggle-type"]
		if item.Checked && !hasToggleType {
			t.Errorf("child %d is checked but has no toggle-type", i)
		}
		if !item.Checked && hasToggleType {
			t.Errorf("child %d is unchecked but has toggle-type", i)
		}
	}
}

func TestMenuLayoutEmpty(t *testing.T) {
	out := menuLayout(nil, 0)
	root := out[1].(layoutItem)
	if len(root.Children) != 0 {
		t.Errorf("empty menu has %d children", len(root.Children))
	}
	if root.Props == nil {
		t.Error("root props is nil")
	}
}

func TestGetLayoutAndRecursion(t *testing.T) {
	tr := &sniTray{emitCh: make(chan struct{}, 1), done: make(chan struct{})}
	tr.SetItems([]Item{{Label: "a"}, {Label: "b"}})
	menu := &menuObject{t: tr}

	rev, root, dbusErr := menu.GetLayout(0, -1, nil)
	if dbusErr != nil {
		t.Fatalf("GetLayout: %v", dbusErr)
	}
	if rev != 1 {
		t.Errorf("revision = %d, want 1 after one SetItems", rev)
	}
	if len(root.Children) != 2 {
		t.Fatalf("children = %d, want 2", len(root.Children))
	}

	// recursionDepth 0 → 只要节点自身（空菜单）。
	_, shallow, dbusErr := menu.GetLayout(0, 0, nil)
	if dbusErr != nil {
		t.Fatalf("GetLayout depth 0: %v", dbusErr)
	}
	if len(shallow.Children) != 0 {
		t.Errorf("depth 0 children = %d, want 0", len(shallow.Children))
	}

	// parentID 指向子项 → 返回该节点。
	_, child, dbusErr := menu.GetLayout(2, -1, nil)
	if dbusErr != nil {
		t.Fatalf("GetLayout parent 2: %v", dbusErr)
	}
	if child.ID != 2 {
		t.Errorf("child id = %d, want 2", child.ID)
	}
	if got := child.Props["label"].Value(); got != "b" {
		t.Errorf("child label = %#v, want %q", got, "b")
	}

	if _, _, dbusErr := menu.GetLayout(99, -1, nil); dbusErr == nil {
		t.Error("GetLayout with unknown parent id: want error, got nil")
	}
}

func TestEventClickDispatchesAction(t *testing.T) {
	tr := &sniTray{emitCh: make(chan struct{}, 1), done: make(chan struct{})}
	called := make(chan struct{}, 1)
	tr.SetItems([]Item{
		{Label: "a", Action: func() { t := 0; _ = t }},
		{Label: "b", Action: func() { called <- struct{}{} }},
	})
	menu := &menuObject{t: tr}

	if dbusErr := menu.Event(2, "clicked", dbus.Variant{}, 0); dbusErr != nil {
		t.Fatalf("Event: %v", dbusErr)
	}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("clicked event did not call item action")
	}

	// 非 clicked 事件、越界 id 都不触发任何回调也不报错。
	if dbusErr := menu.Event(1, "hovered", dbus.Variant{}, 0); dbusErr != nil {
		t.Errorf("hovered event: %v", dbusErr)
	}
	if dbusErr := menu.Event(99, "clicked", dbus.Variant{}, 0); dbusErr != nil {
		t.Errorf("out-of-range id: %v", dbusErr)
	}
	select {
	case <-called:
		t.Fatal("unexpected action invocation")
	case <-time.After(50 * time.Millisecond):
	}
}
