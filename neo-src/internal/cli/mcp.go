package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"little-timer/internal/mcp"
)

const (
	// defaultMCPURL 是 `little-timer mcp` 默认连接的服务地址。
	defaultMCPURL = "http://127.0.0.1:8080"
	// envMCPURL / envMCPToken 是 `little-timer mcp` 的环境变量回退。
	envMCPURL   = "LITTLE_TIMER_URL"
	envMCPToken = "LITTLE_TIMER_TOKEN"
)

// MCPProxyFunc 是 `mcp` 子命令调用的转发器实现。main.go 传入真实实现；
// 测试可传入记录参数的桩。
type MCPProxyFunc func(ctx context.Context, endpoint, token string) error

// newMCPCmd 构建 `little-timer mcp` 子命令：在 stdio 上提供 MCP 协议，
// 并转发到运行中的 little-timer 服务端 /mcp 端点。
//
// 解析优先级：flag > 环境变量（LITTLE_TIMER_URL / LITTLE_TIMER_TOKEN）> 默认值。
// token 不注册为 flag 默认值（避免出现在 --help 输出中），也不打印。
func newMCPCmd(run MCPProxyFunc) *cobra.Command {
	var flagURL, flagToken string

	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run a stdio MCP proxy to a running little-timer server",
		Long: fmt.Sprintf(
			"Run an MCP server over stdio (stdin/stdout) that forwards every request\n"+
				"to the running little-timer server's /mcp endpoint.\n\n"+
				"Server base URL comes from --url, else env %s, else %s.\n"+
				"Bearer token comes from --token or env %s (omitted when auth is off).",
			envMCPURL, defaultMCPURL, envMCPToken,
		),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			endpoint := flagURL
			if endpoint == "" {
				endpoint = os.Getenv(envMCPURL)
			}
			if endpoint == "" {
				endpoint = defaultMCPURL
			}
			token := flagToken
			if token == "" {
				token = os.Getenv(envMCPToken)
			}

			if run == nil {
				run = mcp.RunStdioProxy
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()

			err := run(ctx, endpoint, token)
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		},
	}

	cmd.Flags().StringVar(&flagURL, "url", "",
		fmt.Sprintf("Base URL of the little-timer server (env %s; default %s)", envMCPURL, defaultMCPURL))
	cmd.Flags().StringVar(&flagToken, "token", "",
		fmt.Sprintf("Bearer token for the server (env %s)", envMCPToken))

	return cmd
}
