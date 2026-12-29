package mcp

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	procapp "little-timer/internal/app"
)

// proxyClientName 是 stdio 转发器连接服务端时上报的客户端名。
const proxyClientName = "little-timer-stdio-proxy"

// RunStdioProxy 在 stdin/stdout 上提供 MCP stdio 协议，并把所有请求转发到
// 运行中的 little-timer 服务端 /mcp 端点。工具逻辑只存在于服务端，转发器
// 不直接访问 SQLite。
//
// endpoint 是服务基地址（如 http://127.0.0.1:8080）；token 为空时不附加
// Authorization 头，非空时以 Bearer token 发送。token 不写入日志或错误信息。
func RunStdioProxy(ctx context.Context, endpoint, token string) error {
	return runProxy(ctx, endpoint, token, &sdk.StdioTransport{})
}

// runProxy 是 RunStdioProxy 的可测试核心：localTransport 在测试中替换为
// 内存传输，生产环境固定为 StdioTransport。
func runProxy(ctx context.Context, endpoint, token string, localTransport sdk.Transport) error {
	upstream, err := connectUpstream(ctx, endpoint, token)
	if err != nil {
		return fmt.Errorf("connect MCP server %s: %w", mcpEndpoint(endpoint), err)
	}
	defer upstream.Close()

	proxy, err := newProxyServer(ctx, upstream)
	if err != nil {
		return err
	}
	return proxy.Run(ctx, localTransport)
}

// mcpEndpoint 把服务基地址规范为 /mcp 端点。
func mcpEndpoint(endpoint string) string {
	return strings.TrimRight(endpoint, "/") + "/mcp"
}

// bearerHTTPClient 返回访问服务端 /mcp 的 HTTP client：token 非空时注入
// Authorization: Bearer <token>，否则返回普通 client。
func bearerHTTPClient(token string) *http.Client {
	if token == "" {
		return &http.Client{}
	}
	return &http.Client{
		Transport: &bearerRoundTripper{
			token: token,
			base:  http.DefaultTransport,
		},
	}
}

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (rt *bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+rt.token)
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

// connectUpstream 以 MCP 客户端身份连接服务端 /mcp。
func connectUpstream(ctx context.Context, endpoint, token string) (*sdk.ClientSession, error) {
	client := sdk.NewClient(&sdk.Implementation{
		Name:    proxyClientName,
		Version: procapp.Version,
	}, nil)
	transport := &sdk.StreamableClientTransport{
		Endpoint:   mcpEndpoint(endpoint),
		HTTPClient: bearerHTTPClient(token),
	}
	return client.Connect(ctx, transport, nil)
}

// newProxyServer 拉取服务端工具列表并构建本地 MCP server：每个工具以相同
// 名称/描述/入参 schema 注册，handler 把调用原样转发给服务端。
func newProxyServer(ctx context.Context, upstream *sdk.ClientSession) (*sdk.Server, error) {
	local := sdk.NewServer(&sdk.Implementation{
		Name:    "little-timer",
		Version: procapp.Version,
	}, nil)

	for tool, err := range upstream.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("list MCP tools: %w", err)
		}
		registerProxyTool(local, upstream, tool)
	}
	return local, nil
}

// registerProxyTool 在本地 server 上注册一个转发到 upstream 的工具。
func registerProxyTool(local *sdk.Server, upstream *sdk.ClientSession, tool *sdk.Tool) {
	name := tool.Name
	t := &sdk.Tool{
		Name:         tool.Name,
		Title:        tool.Title,
		Description:  tool.Description,
		InputSchema:  tool.InputSchema,
		OutputSchema: tool.OutputSchema,
		Annotations:  tool.Annotations,
		Icons:        tool.Icons,
	}
	sdk.AddTool[map[string]any, any](local, t,
		func(ctx context.Context, _ *sdk.CallToolRequest, in map[string]any) (*sdk.CallToolResult, any, error) {
			res, err := upstream.CallTool(ctx, &sdk.CallToolParams{
				Name:      name,
				Arguments: in,
			})
			if err != nil {
				return nil, nil, err
			}
			return res, nil, nil
		})
}
