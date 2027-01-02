package tray

import "testing"

func TestWindowsMenuSpecsIDsAndChecked(t *testing.T) {
	items := []Item{
		{Label: "打开界面"},
		{Label: "进入轻量模式", Checked: true},
		{Label: "退出"},
	}

	specs := windowsMenuSpecs(items)
	if len(specs) != len(items) {
		t.Fatalf("windowsMenuSpecs returned %d specs, want %d", len(specs), len(items))
	}
	for i, spec := range specs {
		if spec.ID != uint32(i+1) {
			t.Errorf("spec %d id = %d, want %d", i, spec.ID, i+1)
		}
		if spec.Label != items[i].Label {
			t.Errorf("spec %d label = %q, want %q", i, spec.Label, items[i].Label)
		}
		if spec.Type != mfString {
			t.Errorf("spec %d type = %#x, want MF_STRING(%#x)", i, spec.Type, mfString)
		}
		for _, bit := range []struct {
			name string
			val  uint32
		}{
			{"MIIM_ID", miimID},
			{"MIIM_STRING", miimString},
			{"MIIM_FTYPE", miimFType},
			{"MIIM_STATE", miimState},
		} {
			if spec.Mask&bit.val == 0 {
				t.Errorf("spec %d mask %#x missing %s(%#x)", i, spec.Mask, bit.name, bit.val)
			}
		}

		if items[i].Checked {
			if spec.State&mfsChecked == 0 {
				t.Errorf("spec %d (checked) state = %#x, want MFS_CHECKED(%#x)", i, spec.State, mfsChecked)
			}
		} else if spec.State != 0 {
			t.Errorf("spec %d (unchecked) state = %#x, want 0", i, spec.State)
		}
		if spec.State&^mfsChecked != 0 {
			t.Errorf("spec %d state = %#x has unexpected bits", i, spec.State)
		}
	}
}

func TestWindowsMenuSpecsEmpty(t *testing.T) {
	specs := windowsMenuSpecs(nil)
	if len(specs) != 0 {
		t.Fatalf("windowsMenuSpecs(nil) returned %d specs, want 0", len(specs))
	}
}

func TestMenuItemByID(t *testing.T) {
	items := []Item{
		{Label: "a"},
		{Label: "b"},
		{Label: "c"},
	}

	for i, want := range items {
		got, ok := menuItemByID(items, uint32(i+1))
		if !ok {
			t.Fatalf("menuItemByID(%d) = not found, want %q", i+1, want.Label)
		}
		if got.Label != want.Label {
			t.Errorf("menuItemByID(%d) = %q, want %q", i+1, got.Label, want.Label)
		}
	}

	// 0（菜单被取消）与越界 id 都不映射到任何菜单项。
	if _, ok := menuItemByID(items, 0); ok {
		t.Error("menuItemByID(0) = found, want not found")
	}
	if _, ok := menuItemByID(items, uint32(len(items)+1)); ok {
		t.Error("menuItemByID(len+1) = found, want not found")
	}
	if _, ok := menuItemByID(nil, 1); ok {
		t.Error("menuItemByID on empty menu = found, want not found")
	}
}
