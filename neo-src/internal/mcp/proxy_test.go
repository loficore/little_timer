package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type echoInput struct {
	Text string `json:"text"`
}

type echoOutput struct {
	Echo string `json:"echo"`
}

// newEchoUpstreamServer 启动一个带 Bearer 鉴权的 httptest MCP server，
// 只暴露一个 echo 工具，用于验证 stdio 转发器。
func newEchoUpstreamServer(t *testing.T, token string) *httptest.Server {
	t.Helper()
	upstream := sdk.NewServer(&sdk.Implementation{Name: "echo-upstream", Version: "0.0.1"}, nil)
	sdk.AddTool[echoInput, echoOutput](upstream, &sdk.Tool{
		Name:        "echo",
		Description: "Echo the given text",
	}, func(_ context.Context, _ *sdk.CallToolRequest, in echoInput) (*sdk.CallToolResult, echoOutput, error) {
		return nil, echoOutput{Echo: in.Text}, nil
	})

	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return upstream }, nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestRunStdioProxyForwardsToolsAndCalls(t *testing.T) {
	const token = "test-secret-token"
	upstream := newEchoUpstreamServer(t, token)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	proxyErr := make(chan error, 1)
	go func() {
		// 结尾斜杠用于验证 endpoint 归一化（TrimRight + "/mcp"）。
		proxyErr <- runProxy(ctx, upstream.URL+"/", token, serverTransport)
	}()

	client := sdk.NewClient(&sdk.Implementation{Name: "proxy-test-client", Version: "0.0.1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		select {
		case perr := <-proxyErr:
			t.Fatalf("connect proxy: %v (proxy error: %v)", err, perr)
		default:
		}
		t.Fatalf("connect proxy: %v", err)
	}

	listRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(listRes.Tools) != 1 || listRes.Tools[0].Name != "echo" {
		t.Fatalf("tools = %+v, want single echo tool", listRes.Tools)
	}
	if listRes.Tools[0].Description != "Echo the given text" {
		t.Errorf("description = %q, want %q", listRes.Tools[0].Description, "Echo the given text")
	}
	schema, ok := listRes.Tools[0].InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("input schema type = %T, want map[string]any", listRes.Tools[0].InputSchema)
	}
	props, _ := schema["properties"].(map[string]any)
	if _, ok := props["text"]; !ok {
		t.Errorf("input schema missing text property: %v", schema)
	}

	callRes, err := session.CallTool(ctx, &sdk.CallToolParams{
		Name:      "echo",
		Arguments: map[string]any{"text": "hello"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if callRes.IsError {
		t.Fatalf("CallTool returned tool error: %+v", callRes.Content)
	}
	var out echoOutput
	b, err := json.Marshal(callRes.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal structured content %s: %v", string(b), err)
	}
	if out.Echo != "hello" {
		t.Errorf("echo = %q, want %q", out.Echo, "hello")
	}
	if len(callRes.Content) == 0 {
		t.Fatal("CallTool returned no content blocks")
	}
	text, ok := callRes.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content[0] type = %T, want *sdk.TextContent", callRes.Content[0])
	}
	if !strings.Contains(text.Text, "hello") {
		t.Errorf("content text = %q, want it to contain %q", text.Text, "hello")
	}

	_ = session.Close()
	cancel()
	select {
	case perr := <-proxyErr:
		if perr != nil && !strings.Contains(perr.Error(), context.Canceled.Error()) {
			t.Fatalf("runProxy returned unexpected error: %v", perr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runProxy did not stop after session close")
	}
}

func TestBearerHTTPClient(t *testing.T) {
	var gotAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	req, err := http.NewRequest(http.MethodGet, ts.URL, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := bearerHTTPClient("").Do(req); err != nil {
		t.Fatalf("Do without token: %v", err)
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q without token, want empty", gotAuth)
	}

	gotAuth = ""
	req2, err := http.NewRequest(http.MethodGet, ts.URL, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := bearerHTTPClient("tok-123").Do(req2); err != nil {
		t.Fatalf("Do with token: %v", err)
	}
	if gotAuth != "Bearer tok-123" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer tok-123")
	}
}

func TestRunStdioProxyConnectErrorHidesToken(t *testing.T) {
	const token = "super-secret-token"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := runProxy(ctx, "://invalid-endpoint", token, &sdk.StdioTransport{})
	if err == nil {
		t.Fatal("runProxy with invalid endpoint succeeded, want error")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("error leaked token: %v", err)
	}
}
