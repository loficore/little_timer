// CLI 的 smoke test。目标：证明 Cobra 接线可编译、平台默认值正确，
// 且 serve 回调路径端到端打通（回调收到正确的 ServeOptions）。
package cli

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestDefaultsLinux 确认 Linux/BSD/macOS 默认是 http-only。
func TestDefaultsLinux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skipf("linux test on %s", runtime.GOOS)
	}
	if !defaultHTTPOnly() {
		t.Errorf("defaultHTTPOnly on %s = false, want true", runtime.GOOS)
	}
}

// TestRunServeCallbackReceivesOptions 接上回调，断言
// `root --http-only=false --port 9090` 之后它看到正确的 ServeOptions。
// 覆盖 root.RunE → invokeServe → 回调 这条路径。
func TestRunServeCallbackReceivesOptions(t *testing.T) {
	var got *ServeOptions
	root := NewRootCmd(Hooks{Serve: func(opts *ServeOptions) error {
		got = opts
		return nil
	}})

	root.SetArgs([]string{"--http-only=false", "--port", "9090", "--db-path", "/tmp/cli-test.db"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got == nil {
		t.Fatal("callback never invoked")
	}
	if got.HTTPOnly {
		t.Errorf("HTTPOnly = true, want false (user passed --http-only=false)")
	}
	if got.Port != 9090 {
		t.Errorf("Port = %d, want 9090", got.Port)
	}
	if got.DBPath != "/tmp/cli-test.db" {
		t.Errorf("DBPath = %q, want /tmp/cli-test.db", got.DBPath)
	}
}

// TestWebviewFlagResolves 确认 `--webview` 会把 HTTPOnly 置为 false。
func TestWebviewFlagResolves(t *testing.T) {
	var got *ServeOptions
	root := NewRootCmd(Hooks{Serve: func(opts *ServeOptions) error {
		got = opts
		return nil
	}})

	root.SetArgs([]string{"--webview"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got == nil {
		t.Fatal("callback never invoked")
	}
	if got.HTTPOnly {
		t.Errorf("HTTPOnly = true after --webview, want false (--webview disables http-only)")
	}
}

// TestContradictoryFlagsErrors 确认 --http-only + --webview 会报错，
// 而不是让“后写的 flag 生效”这种静默行为迷惑用户。
func TestContradictoryFlagsErrors(t *testing.T) {
	root := NewRootCmd(Hooks{})
	root.SetArgs([]string{"--http-only", "--webview"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	err := root.Execute()
	if err == nil {
		t.Fatal("Execute succeeded; want error for contradictory flags")
	}
}

// TestSubcommandServeWorks 确认 `serve --http-only --port 9090`
// 同样带着正确 options 抵达回调（子命令路径）。
func TestSubcommandServeWorks(t *testing.T) {
	var got *ServeOptions
	root := NewRootCmd(Hooks{Serve: func(opts *ServeOptions) error {
		got = opts
		return nil
	}})

	root.SetArgs([]string{"serve", "--http-only", "--port", "7777"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got == nil {
		t.Fatal("serve subcommand did not invoke callback")
	}
	if got.Port != 7777 {
		t.Errorf("Port = %d, want 7777", got.Port)
	}
}

// TestServeFlags_Keystore 确认 --keystore / --key-file 原样解析进 ServeOptions。
func TestServeFlags_Keystore(t *testing.T) {
	var got *ServeOptions
	root := NewRootCmd(Hooks{Serve: func(opts *ServeOptions) error {
		got = opts
		return nil
	}})

	root.SetArgs([]string{"--keystore", "file", "--key-file", "/tmp/k"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got == nil {
		t.Fatal("callback never invoked")
	}
	if got.Keystore != "file" {
		t.Errorf("Keystore = %q, want %q", got.Keystore, "file")
	}
	if got.KeyFile != "/tmp/k" {
		t.Errorf("KeyFile = %q, want %q", got.KeyFile, "/tmp/k")
	}
}

// TestServeFlags_KeystoreDefaults 确认不传 flag 时默认 Keystore 为 "auto"、
// KeyFile 为空（由 server 侧推导与 DB 同目录的默认路径）。
func TestServeFlags_KeystoreDefaults(t *testing.T) {
	var got *ServeOptions
	root := NewRootCmd(Hooks{Serve: func(opts *ServeOptions) error {
		got = opts
		return nil
	}})

	root.SetArgs([]string{"--http-only"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got == nil {
		t.Fatal("callback never invoked")
	}
	if got.Keystore != "auto" {
		t.Errorf("Keystore = %q, want %q", got.Keystore, "auto")
	}
	if got.KeyFile != "" {
		t.Errorf("KeyFile = %q, want empty", got.KeyFile)
	}
}

// TestServeFlags_Host 确认 --host 原样解析进 ServeOptions，且默认绑回环。
//
// 任务库是本机私人数据：默认绑 0.0.0.0 会把它暴露到局域网与 VPN，
// 所以默认值必须是 127.0.0.1。
func TestServeFlags_Host(t *testing.T) {
	newRoot := func(got **ServeOptions) *cobra.Command {
		return NewRootCmd(Hooks{Serve: func(opts *ServeOptions) error {
			*got = opts
			return nil
		}})
	}

	// 默认值：只绑回环。
	var got *ServeOptions
	root := newRoot(&got)
	root.SetArgs([]string{"--http-only"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got == nil {
		t.Fatal("callback never invoked")
	}
	if got.Host != DefaultHost {
		t.Errorf("Host = %q, want %q", got.Host, DefaultHost)
	}
	if got.Host == "0.0.0.0" || got.Host == "" {
		t.Errorf("Host = %q, 不应默认监听所有网卡", got.Host)
	}

	// 显式传参：原样生效。
	got = nil
	root = newRoot(&got)
	root.SetArgs([]string{"--http-only", "--host", "0.0.0.0"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got == nil {
		t.Fatal("callback never invoked")
	}
	if got.Host != "0.0.0.0" {
		t.Errorf("Host = %q, want %q", got.Host, "0.0.0.0")
	}
}

// TestServeFlags_NoTray 确认 --no-tray 解析进 ServeOptions，且默认不传时为
// false（webview 形态默认建托盘，用户显式 --no-tray 才跳过）。
func TestServeFlags_NoTray(t *testing.T) {
	var got *ServeOptions
	run := func(args ...string) *ServeOptions {
		got = nil
		root := NewRootCmd(Hooks{Serve: func(opts *ServeOptions) error {
			got = opts
			return nil
		}})
		root.SetArgs(args)
		root.SetOut(new(bytes.Buffer))
		root.SetErr(new(bytes.Buffer))
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v): %v", args, err)
		}
		if got == nil {
			t.Fatalf("Execute(%v): callback never invoked", args)
		}
		return got
	}

	if opts := run("--http-only"); opts.NoTray {
		t.Errorf("NoTray = true without --no-tray, want false")
	}
	if opts := run("--webview", "--no-tray"); !opts.NoTray {
		t.Errorf("NoTray = false with --no-tray, want true")
	}
	if opts := run("serve", "--no-tray"); !opts.NoTray {
		t.Errorf("serve --no-tray: NoTray = false, want true")
	}
}

// TestVersionSubcommandJustPrints 确认 `version` 不会调用 serve 回调
// （能抓住误覆盖 root.RunE 的情况）。
func TestVersionSubcommandJustPrints(t *testing.T) {
	var called bool
	root := NewRootCmd(Hooks{Serve: func(opts *ServeOptions) error {
		called = true
		return nil
	}})

	root.SetArgs([]string{"version"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if called {
		t.Error("serve callback was invoked from `version` subcommand")
	}
}

// TestUISubcommandCallsUIFuncWithURL 确认 `ui --url <URL>` 把 URL
// 原样交给 Hooks.UI 回调（窗口二进制靠它打开指向核心服务的页面）。
func TestUISubcommandCallsUIFuncWithURL(t *testing.T) {
	var got string
	root := NewRootCmd(Hooks{UI: func(url string) error { got = url; return nil }})
	root.SetArgs([]string{"ui", "--url", "http://127.0.0.1:8080/?runtime=webview"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got != "http://127.0.0.1:8080/?runtime=webview" {
		t.Fatalf("url = %q", got)
	}
}

// TestUISubcommandRequiresURL 确认缺 --url 时报错，而不是打开空白窗口。
func TestUISubcommandRequiresURL(t *testing.T) {
	root := NewRootCmd(Hooks{UI: func(url string) error { return nil }})
	root.SetArgs([]string{"ui"})
	if err := root.Execute(); err == nil {
		t.Fatal("want error when --url missing")
	}
}

// TestUISubcommandNoHookErrors 确认未接线 UI 回调（如未带 webview tag 编译）
// 时返回明确错误，而不是静默退出 0。
func TestUISubcommandNoHookErrors(t *testing.T) {
	root := NewRootCmd(Hooks{})
	root.SetArgs([]string{"ui", "--url", "http://127.0.0.1:8080/"})
	err := root.Execute()
	if err == nil {
		t.Fatal("want error when UI hook is nil")
	}
	if !strings.Contains(err.Error(), "webview support not compiled in") {
		t.Fatalf("err = %q, want webview-not-compiled hint", err.Error())
	}
}

// TestUISubcommandNoHookReportedBeforeMissingURL 确认未接线的错误优先于
// --url 必填检查（「重新带 -tags webview 编译」比补 flag 更说明问题）。
func TestUISubcommandNoHookReportedBeforeMissingURL(t *testing.T) {
	root := NewRootCmd(Hooks{})
	root.SetArgs([]string{"ui"})
	err := root.Execute()
	if err == nil {
		t.Fatal("want error when UI hook is nil")
	}
	if !strings.Contains(err.Error(), "webview support not compiled in") {
		t.Fatalf("err = %q, want webview-not-compiled hint before --url check", err.Error())
	}
}

// TestStopSubcommandCallsStopFunc 确认 `stop` 从默认 DB 路径推导出
// instance.json 路径并交给 Hooks.Stop。
func TestStopSubcommandCallsStopFunc(t *testing.T) {
	var got string
	root := NewRootCmd(Hooks{Stop: func(p string) error { got = p; return nil }})
	root.SetArgs([]string{"stop"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.HasSuffix(got, "instance.json") {
		t.Fatalf("Stop instance path = %q, want .../instance.json", got)
	}
}

// TestStopSubcommandNoHookErrors 确认未接线 Stop 回调时返回明确错误。
func TestStopSubcommandNoHookErrors(t *testing.T) {
	root := NewRootCmd(Hooks{})
	root.SetArgs([]string{"stop"})
	root.SetOut(new(bytes.Buffer))
	root.SetErr(new(bytes.Buffer))
	err := root.Execute()
	if err == nil {
		t.Fatal("want error when Stop hook is nil")
	}
	if !strings.Contains(err.Error(), "stop: not wired") {
		t.Fatalf("err = %q, want stop: not wired", err.Error())
	}
}
