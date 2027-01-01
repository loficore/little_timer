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
