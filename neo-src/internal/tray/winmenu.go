package tray

// Win32 菜单标志（winuser.h）。这些常量与菜单参数构造放在无构建标签的文件里，
// 让 id 递增、Checked → MFS_CHECKED 的映射能在任意平台上做纯逻辑单元测试。

const (
	mfString   uint32 = 0x00000000 // MF_STRING
	mfsChecked uint32 = 0x00000008 // MFS_CHECKED

	miimState  uint32 = 0x00000001 // MIIM_STATE
	miimID     uint32 = 0x00000002 // MIIM_ID
	miimString uint32 = 0x00000040 // MIIM_STRING
	miimFType  uint32 = 0x00000100 // MIIM_FTYPE
)

// menuItemSpec 是一个 MENUITEMINFOW 的构造参数（cch 恒为 0，字符串以 NUL
// 结尾；hSubMenu 等其它字段保持不变）。
type menuItemSpec struct {
	// ID 是菜单命令 id，从 1 开始递增（0 保留给「无选择」）。
	ID    uint32
	Label string
	Mask  uint32
	Type  uint32
	State uint32
}

// windowsMenuSpecs 把托盘菜单项转成弹出菜单的 MENUITEMINFOW 参数。
//
// 第 i 项（从 0 起）的命令 id 为 i+1；Checked 映射到 MFS_CHECKED 状态位。
func windowsMenuSpecs(items []Item) []menuItemSpec {
	specs := make([]menuItemSpec, 0, len(items))
	for i, item := range items {
		spec := menuItemSpec{
			ID:    uint32(i + 1),
			Label: item.Label,
			Mask:  miimID | miimString | miimFType | miimState,
			Type:  mfString,
		}
		if item.Checked {
			spec.State |= mfsChecked
		}
		specs = append(specs, spec)
	}
	return specs
}

// menuItemByID 把 TrackPopupMenuEx 返回的命令 id 映射回菜单项。
//
// id 为 0（用户取消菜单）或越界时返回 false。
func menuItemByID(items []Item, id uint32) (Item, bool) {
	if id < 1 || int(id) > len(items) {
		return Item{}, false
	}
	return items[id-1], true
}
