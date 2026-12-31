package mcp_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"little-timer/internal/domain"
	lt_http "little-timer/internal/http"
	httpapp "little-timer/internal/http/app"
	"little-timer/internal/keystore/keystoretest"
	"little-timer/internal/settings"
	"little-timer/internal/storage"
)

// newTestApp 构建带真实 SQLite + SettingsManager 的 App，供 MCP 测试使用。
func newTestApp(t *testing.T) *httpapp.App {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")

	sqlite := storage.NewSqliteManager().Init(dbPath)
	if err := sqlite.Open(); err != nil {
		t.Fatalf("sqlite open: %v", err)
	}
	if err := sqlite.Migrate(); err != nil {
		t.Fatalf("sqlite migrate: %v", err)
	}
	t.Cleanup(func() { _ = sqlite.Close() })

	sm, err := settings.NewFromSqliteManager(sqlite, dbPath)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}

	a := httpapp.NewApp(
		domain.NewClockManager(domain.NewDefaultClockTaskConfig()),
		sm,
		sqlite,
		nil,
		dbPath,
	)
	a.Keystore = keystoretest.New("secret-service", true)
	_ = a.Secrets()
	return a
}

// enableAuth 开启鉴权并返回 token。
func enableAuth(t *testing.T, a *httpapp.App) string {
	t.Helper()
	token := httpapp.GenerateToken()
	if err := a.Settings.UpdateAuth(domain.SettingsAuth{AuthEnabled: true, AuthToken: token}); err != nil {
		t.Fatalf("enable auth: %v", err)
	}
	return token
}

// bearerTransport 给每个请求加上 Authorization: Bearer <token>。
type bearerTransport struct {
	token string
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r2)
}

// connectMCP 通过 Streamable HTTP 连接测试服务器。
func connectMCP(t *testing.T, endpoint, token string) *sdk.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client := sdk.NewClient(&sdk.Implementation{Name: "mcp-test", Version: "1"}, nil)
	transport := &sdk.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           &http.Client{Transport: bearerTransport{token: token}},
		DisableStandaloneSSE: true,
	}
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("connect MCP: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// decodeStructured 把 CallToolResult.StructuredContent 解码到 v。
func decodeStructured(t *testing.T, res *sdk.CallToolResult, v any) {
	t.Helper()
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("unmarshal structured content %s: %v", string(b), err)
	}
}

func TestMCPHTTP_RequiresAuth(t *testing.T) {
	a := newTestApp(t)
	enableAuth(t, a)

	gin.SetMode(gin.TestMode)
	srv := httptest.NewServer(lt_http.NewRouter(a, "*"))
	defer srv.Close()

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /mcp: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST /mcp without token: status = %d, want 401", resp.StatusCode)
	}
}

func TestMCPHTTP_InitializeAndCallTaskCreate(t *testing.T) {
	a := newTestApp(t)
	token := enableAuth(t, a)

	gin.SetMode(gin.TestMode)
	srv := httptest.NewServer(lt_http.NewRouter(a, "*"))
	defer srv.Close()

	session := connectMCP(t, srv.URL+"/mcp", token)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	found := false
	for _, tool := range tools.Tools {
		if tool.Name == "task_create" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("ListTools missing task_create; got %d tools", len(tools.Tools))
	}

	res, err := session.CallTool(ctx, &sdk.CallToolParams{
		Name: "task_create",
		Arguments: map[string]any{
			"title": "from mcp",
		},
	})
	if err != nil {
		t.Fatalf("CallTool task_create: %v", err)
	}
	if res.IsError {
		t.Fatalf("task_create returned tool error: %+v", res.Content)
	}

	var out struct {
		Task struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"task"`
	}
	decodeStructured(t, res, &out)
	if out.Task.ID == 0 || out.Task.Title != "from mcp" {
		t.Fatalf("unexpected task_create output: %+v", out)
	}

	rows, err := a.SQLite.Tasks().ListTasksFiltered(storage.TaskListFilter{Limit: 10})
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	if len(rows) != 1 || rows[0].Title != "from mcp" {
		t.Fatalf("DB tasks = %+v, want one task titled 'from mcp'", rows)
	}
}

func TestMCPTaskComplete_ReturnsNextTaskID(t *testing.T) {
	a := newTestApp(t)
	token := enableAuth(t, a)

	gin.SetMode(gin.TestMode)
	srv := httptest.NewServer(lt_http.NewRouter(a, "*"))
	defer srv.Close()

	session := connectMCP(t, srv.URL+"/mcp", token)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	createRes, err := session.CallTool(ctx, &sdk.CallToolParams{
		Name: "task_create",
		Arguments: map[string]any{
			"title":           "daily recurring",
			"due_date":        "2026-01-01",
			"recurrence_rule": "FREQ=DAILY",
		},
	})
	if err != nil {
		t.Fatalf("CallTool task_create: %v", err)
	}
	if createRes.IsError {
		t.Fatalf("task_create returned tool error: %+v", createRes.Content)
	}
	var created struct {
		Task struct {
			ID      int64 `json:"id"`
			Version int64 `json:"version"`
		} `json:"task"`
	}
	decodeStructured(t, createRes, &created)
	if created.Task.ID == 0 {
		t.Fatalf("task_create returned no id: %+v", created)
	}

	completeRes, err := session.CallTool(ctx, &sdk.CallToolParams{
		Name: "task_complete",
		Arguments: map[string]any{
			"id":      created.Task.ID,
			"version": created.Task.Version,
		},
	})
	if err != nil {
		t.Fatalf("CallTool task_complete: %v", err)
	}
	if completeRes.IsError {
		t.Fatalf("task_complete returned tool error: %+v", completeRes.Content)
	}
	var completed struct {
		Task struct {
			ID         int64  `json:"id"`
			Status     string `json:"status"`
			NextTaskID *int64 `json:"next_task_id"`
		} `json:"task"`
	}
	decodeStructured(t, completeRes, &completed)
	if completed.Task.Status != "done" {
		t.Fatalf("status = %q, want done", completed.Task.Status)
	}
	if completed.Task.NextTaskID == nil || *completed.Task.NextTaskID == 0 {
		t.Fatalf("next_task_id = %v, want non-nil", completed.Task.NextTaskID)
	}
	next, _, err := a.SQLite.Tasks().GetTask(*completed.Task.NextTaskID)
	if err != nil || next == nil {
		t.Fatalf("next task %d not found: %v", *completed.Task.NextTaskID, err)
	}
	if next.Title != "daily recurring" || next.DueDate == nil || *next.DueDate != "2026-01-02" {
		t.Fatalf("next task = %+v, want title 'daily recurring' due 2026-01-02", next)
	}
}
