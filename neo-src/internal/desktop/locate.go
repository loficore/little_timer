package desktop

import (
	"fmt"
	"os"
	"path/filepath"
)

// uiBinEnv 覆盖窗口二进制的查找结果。
//
// 开发机上的源码树布局、或者手动跑测试时，窗口二进制不一定在核心旁边；
// 这个变量给一条明确的出路（也方便本地跑「核心 + 窗口」的手工验收）。
const uiBinEnv = "LITTLE_TIMER_UI_BIN"

// FindUIBinary 找窗口二进制：$LITTLE_TIMER_UI_BIN → 核心二进制同目录的
// 窗口二进制（候选名见 uiBinaryNames）。都找不到返回错误。
//
// 找不到就报错、不静默降级 —— 静默降级会变成「用户点了图标没反应」。
func FindUIBinary() (string, error) {
	if p := os.Getenv(uiBinEnv); p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return findUIBinaryIn(filepath.Dir(exe), uiBinaryNames())
}

// findUIBinaryIn 在 dir 里按 names 的顺序找第一个「存在且不是目录」的同名
// 文件。同名目录不算（那是安装布局出错，不是可执行文件）。
func findUIBinaryIn(dir string, names []string) (string, error) {
	for _, name := range names {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("window binary not found in %s (looked for %v); set %s",
		dir, names, uiBinEnv)
}
