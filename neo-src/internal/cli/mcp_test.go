package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// TestMCPCmdFlags 确认 --url / --token 优先于环境变量，并且 token 不出现在输出里。
func TestMCPCmdFlags(t *testing.T) {
	t.Setenv(envMCPURL, "http://env-host:1111")
	t.Setenv(envMCPToken, "env-token-value")

	var gotEndpoint, gotToken string
	called := false
	cmd := newMCPCmd(func(_ context.Context, endpoint, token string) error {
		called = true
		gotEndpoint, gotToken = endpoint, token
		return nil
	})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--url", "http://127.0.0.1:9090", "--token", "flag-token-value"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !called {
		t.Fatal("proxy func not called")
	}
	if gotEndpoint != "http://127.0.0.1:9090" {
		t.Errorf("endpoint = %q, want %q", gotEndpoint, "http://127.0.0.1:9090")
	}
	if gotToken != "flag-token-value" {
		t.Errorf("token = %q, want %q", gotToken, "flag-token-value")
	}
	if strings.Contains(out.String(), "flag-token-value") {
		t.Errorf("command output leaked token: %q", out.String())
	}
}

// TestMCPCmdEnvFallback 确认未传 flag 时回退到 LITTLE_TIMER_URL / LITTLE_TIMER_TOKEN。
func TestMCPCmdEnvFallback(t *testing.T) {
	t.Setenv(envMCPURL, "http://127.0.0.1:8081")
	t.Setenv(envMCPToken, "env-token-value")

	var gotEndpoint, gotToken string
	called := false
	cmd := newMCPCmd(func(_ context.Context, endpoint, token string) error {
		called = true
		gotEndpoint, gotToken = endpoint, token
		return nil
	})
	cmd.SetOut(new(bytes.Buffer))
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !called {
		t.Fatal("proxy func not called")
	}
	if gotEndpoint != "http://127.0.0.1:8081" {
		t.Errorf("endpoint = %q, want env value", gotEndpoint)
	}
	if gotToken != "env-token-value" {
		t.Errorf("token = %q, want env value", gotToken)
	}
}

// TestMCPCmdDefaults 确认没有 flag 也没有 env 时使用默认 URL 且 token 为空。
func TestMCPCmdDefaults(t *testing.T) {
	t.Setenv(envMCPURL, "")
	t.Setenv(envMCPToken, "")

	var gotEndpoint, gotToken string
	called := false
	cmd := newMCPCmd(func(_ context.Context, endpoint, token string) error {
		called = true
		gotEndpoint, gotToken = endpoint, token
		return nil
	})
	cmd.SetOut(new(bytes.Buffer))
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !called {
		t.Fatal("proxy func not called")
	}
	if gotEndpoint != defaultMCPURL {
		t.Errorf("endpoint = %q, want %q", gotEndpoint, defaultMCPURL)
	}
	if gotToken != "" {
		t.Errorf("token = %q, want empty", gotToken)
	}
}

// TestMCPCmdUsageHidesToken 确认 --help 输出不包含 env 或 flag 传入的 token 值。
func TestMCPCmdUsageHidesToken(t *testing.T) {
	const secret = "super-secret-token-value"
	t.Setenv(envMCPToken, secret)

	usage := captureMCPUsage(t, nil, "--help")
	if strings.Contains(usage, secret) {
		t.Fatalf("usage leaked env token:\n%s", usage)
	}
	if !strings.Contains(usage, "--url") || !strings.Contains(usage, "--token") {
		t.Fatalf("usage missing --url/--token flags:\n%s", usage)
	}

	usage = captureMCPUsage(t, nil, "--token", secret, "--help")
	if strings.Contains(usage, secret) {
		t.Fatalf("usage leaked --token value:\n%s", usage)
	}
}

func captureMCPUsage(t *testing.T, run MCPProxyFunc, args ...string) string {
	t.Helper()
	if run == nil {
		run = func(context.Context, string, string) error { return nil }
	}
	cmd := newMCPCmd(run)
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute(%v): %v", args, err)
	}
	return buf.String()
}

// TestMCPCmdPropagatesError 确认代理错误原样返回。
func TestMCPCmdPropagatesError(t *testing.T) {
	want := errors.New("proxy boom")
	cmd := newMCPCmd(func(context.Context, string, string) error { return want })
	cmd.SetOut(new(bytes.Buffer))
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs(nil)
	if err := cmd.Execute(); !errors.Is(err, want) {
		t.Fatalf("Execute error = %v, want %v", err, want)
	}
}

// TestMCPCmdCanceledExitsCleanly 确认 ctx 取消（Ctrl-C / SIGTERM）不被当成失败。
func TestMCPCmdCanceledExitsCleanly(t *testing.T) {
	cmd := newMCPCmd(func(context.Context, string, string) error { return context.Canceled })
	cmd.SetOut(new(bytes.Buffer))
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute error = %v, want nil for context.Canceled", err)
	}
}

// TestRootHasMCPSubcommand 确认 NewRootCmd 挂载了 mcp 子命令及其 flags。
func TestRootHasMCPSubcommand(t *testing.T) {
	root := NewRootCmd(Hooks{})
	cmd, _, err := root.Find([]string{"mcp"})
	if err != nil {
		t.Fatalf("Find(mcp): %v", err)
	}
	if cmd == nil || cmd.Name() != "mcp" {
		t.Fatalf("Find(mcp) = %v, want mcp command", cmd)
	}
	if cmd.Flags().Lookup("url") == nil {
		t.Error("mcp subcommand missing --url flag")
	}
	if cmd.Flags().Lookup("token") == nil {
		t.Error("mcp subcommand missing --token flag")
	}
}
