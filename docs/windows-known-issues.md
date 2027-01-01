# Windows 实机 GUI 验收发现的问题（待修）

来源：2026-12-31 在 Windows 11（DESKTOP-V11B9P5，`windows/amd64`）上对 HEAD 的
`webview,embed_ui` 构建做 GUI 实机验收时记录。均为文案 / 行为瑕疵，不阻塞验收主流程。

## 1. 凭据不可用告警在 Windows 上沿用 Linux 文案

`credentials.unavailable_detail`（`assets/i18n/{zh,en,jp}.json`）写给用户的是
「sway / 最小安装可运行 gnome-keyring-daemon ... 或安装 KWallet / KeePassXC」。
Windows 上 DPAPI 解封失败（如跨账户 / 篡改 blob）时也会展示这段文案，属误导。
应像 Android 的 `unavailable_detail_android` 一样增加 Windows 专用文案
（DPAPI 绑定当前 Windows 账户、跨账户/跨机不可解，按「重置凭据」恢复）。

## 2. 「重置凭据」确认框仍提及已移除的 API Key

`credentials.reset_confirm` 写「清空全部已保存的凭据（API Key、WebDAV / S3 备份凭据）」。
内置 AI 已在 #79 移除，当前只剩备份凭据，文案应去掉 API Key。
（三种语言同步改。）

## 3. `embed_ui` 构建的窗口地址硬编码 `127.0.0.1:8080`

`internal/webview/url_embed.go` 的 `defaultAppURL` 固定为
`http://127.0.0.1:8080/?runtime=webview`，不跟随 `serve --port`。
用非 8080 端口启动 webview 形态时，窗口打开后是「127.0.0.1 拒绝连接」
（ERR_CONNECTION_REFUSED），没有任何提示说明是端口不匹配。
应把 `--port` 传给 webview 包（或由主流程拼 URL），而不是编译期写死。
