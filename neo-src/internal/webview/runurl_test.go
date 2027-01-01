//go:build !webview

// 桩实现（未启用 `-tags webview`）的行为：RunURL 必须返回带安装指引的
// 友好错误，而不是静默成功或无提示 panic。
package webview

import (
	"strings"
	"testing"
)

func TestRunURLStubReturnsNotCompiledIn(t *testing.T) {
	err := RunURL("http://127.0.0.1:8080/?runtime=webview")
	if err == nil {
		t.Fatal("RunURL on !webview build returned nil, want error")
	}
	if !strings.Contains(err.Error(), "webview support not compiled in") {
		t.Fatalf("RunURL error = %q, want it to contain %q", err.Error(), "webview support not compiled in")
	}
}

// TestStubErrorsShareMessage 确认 Run / RunURL 两个空实现返回同一份
// 可操作错误（避免两条文案漂移）。
func TestStubErrorsShareMessage(t *testing.T) {
	runErr := Run()
	urlErr := RunURL("http://127.0.0.1:8080/")
	if runErr == nil || urlErr == nil {
		t.Fatalf("Run()/RunURL() = %v / %v, want both non-nil", runErr, urlErr)
	}
	if runErr.Error() != urlErr.Error() {
		t.Fatalf("Run error = %q\nRunURL error = %q\nwant identical messages", runErr, urlErr)
	}
}
