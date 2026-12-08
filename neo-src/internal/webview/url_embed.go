//go:build webview && embed_ui

// webview 生产 URL：指向 :8080 上的进程内 HTTP server，
// 由它提供内嵌的 HTML 构建产物。
//
// 编译时使用 `-tags "webview,embed_ui"` 启用此 URL。

package webview

import "os"

const defaultAppURL = "http://127.0.0.1:8080/?runtime=webview"

// appURL 是窗口导航的目标。默认指向进程内 server；
// 仅供测量/调试用 LT_WEBVIEW_URL 覆盖（例如加载空白页量引擎地板），
// 生产不设置该环境变量时行为与之前完全一致。
var appURL = defaultAppURL

func init() {
	if v := os.Getenv("LT_WEBVIEW_URL"); v != "" {
		appURL = v
	}
}
