package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"little-timer/internal/domain"
	"little-timer/internal/http/app"
)

// fakeControl 记录 ShowWindow / Stop 被调用的次数，并可注入错误。
type fakeControl struct {
	mu        sync.Mutex
	status    ControlStatus
	showCalls int
	stopCalls int
	showErr   error
	stopErr   error
}

func (f *fakeControl) ShowWindow() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.showCalls++
	return f.showErr
}

func (f *fakeControl) Stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalls++
	return f.stopErr
}

func (f *fakeControl) Status() ControlStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeControl) snapshot() (show, stop int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.showCalls, f.stopCalls
}

func newControlTestRouter(t *testing.T, ctl Control, token string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	a := app.NewApp(
		domain.NewClockManager(domain.NewDefaultClockTaskConfig()),
		nil, // settings：Auth 中间件放行，控制端点走自己的 token 校验
		nil, // sqlite
		nil, // backup
		filepath.Join(t.TempDir(), "test.db"),
	)
	return NewRouterWithControl(a, "*", nil, ctl, token)
}

func doControl(t *testing.T, r *gin.Engine, method, path, authHeader string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	return body
}

func TestControlValidToken(t *testing.T) {
	ctl := &fakeControl{status: ControlStatus{Mode: "webview", WindowRunning: true}}
	r := newControlTestRouter(t, ctl, "s3cret")

	// GET /control/ping
	w := doControl(t, r, http.MethodGet, "/control/ping", "Bearer s3cret")
	if w.Code != http.StatusOK {
		t.Fatalf("ping status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["ok"] != true {
		t.Fatalf("ping ok = %v, want true", body["ok"])
	}
	if body["mode"] != "webview" {
		t.Fatalf("ping mode = %v, want webview", body["mode"])
	}
	if body["window_running"] != true {
		t.Fatalf("ping window_running = %v, want true", body["window_running"])
	}

	// POST /control/show-window
	w = doControl(t, r, http.MethodPost, "/control/show-window", "Bearer s3cret")
	if w.Code != http.StatusOK {
		t.Fatalf("show-window status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	if decodeBody(t, w)["ok"] != true {
		t.Fatalf("show-window body = %q, want ok:true", w.Body.String())
	}

	// POST /control/stop
	w = doControl(t, r, http.MethodPost, "/control/stop", "Bearer s3cret")
	if w.Code != http.StatusOK {
		t.Fatalf("stop status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	if decodeBody(t, w)["ok"] != true {
		t.Fatalf("stop body = %q, want ok:true", w.Body.String())
	}

	show, stop := ctl.snapshot()
	if show != 1 || stop != 1 {
		t.Fatalf("calls show=%d stop=%d, want 1/1", show, stop)
	}
}

func TestControlWrongTokenIs404(t *testing.T) {
	ctl := &fakeControl{status: ControlStatus{Mode: "webview", WindowRunning: true}}
	r := newControlTestRouter(t, ctl, "s3cret")

	cases := []struct {
		name string
		auth string
	}{
		{"wrong token", "Bearer nope"},
		{"missing header", ""},
		{"wrong scheme", "Basic s3cret"},
		{"empty bearer", "Bearer "},
	}
	paths := []struct {
		method, path string
	}{
		{http.MethodGet, "/control/ping"},
		{http.MethodPost, "/control/show-window"},
		{http.MethodPost, "/control/stop"},
	}
	for _, c := range cases {
		for _, p := range paths {
			w := doControl(t, r, p.method, p.path, c.auth)
			if w.Code != http.StatusNotFound {
				t.Errorf("%s %s (%s) = %d, want 404", p.method, p.path, c.name, w.Code)
			}
		}
	}
	if show, stop := ctl.snapshot(); show != 0 || stop != 0 {
		t.Fatalf("Control called on auth failure: show=%d stop=%d, want 0/0", show, stop)
	}
}

// 未配置 token 时（token == ""）任何请求都按 404 处理，而不是放行。
func TestControlNoTokenConfiguredIs404(t *testing.T) {
	ctl := &fakeControl{status: ControlStatus{Mode: "webview", WindowRunning: true}}
	r := newControlTestRouter(t, ctl, "")

	for _, auth := range []string{"", "Bearer ", "Bearer anything"} {
		for _, p := range []struct{ method, path string }{
			{http.MethodGet, "/control/ping"},
			{http.MethodPost, "/control/show-window"},
			{http.MethodPost, "/control/stop"},
		} {
			w := doControl(t, r, p.method, p.path, auth)
			if w.Code != http.StatusNotFound {
				t.Errorf("%s %s (auth=%q) = %d, want 404", p.method, p.path, auth, w.Code)
			}
		}
	}
	if show, stop := ctl.snapshot(); show != 0 || stop != 0 {
		t.Fatalf("Control called with no token configured: show=%d stop=%d", show, stop)
	}
}

func TestControlNilReturns501(t *testing.T) {
	r := newControlTestRouter(t, nil, "s3cret")

	w := doControl(t, r, http.MethodGet, "/control/ping", "Bearer s3cret")
	if w.Code != http.StatusNotImplemented {
		t.Fatalf("ping with nil control = %d, want 501 (body %q)", w.Code, w.Body.String())
	}
	// nil control 时鉴权仍然先执行：错误 token → 404（不泄露端点存在）。
	w = doControl(t, r, http.MethodGet, "/control/ping", "Bearer nope")
	if w.Code != http.StatusNotFound {
		t.Fatalf("ping nil control + bad token = %d, want 404", w.Code)
	}
}

func TestControlShowWindowHTTPOnlyIs409(t *testing.T) {
	ctl := &fakeControl{status: ControlStatus{Mode: "http-only", WindowRunning: false}}
	r := newControlTestRouter(t, ctl, "s3cret")

	w := doControl(t, r, http.MethodPost, "/control/show-window", "Bearer s3cret")
	if w.Code != http.StatusConflict {
		t.Fatalf("show-window http-only = %d, want 409 (body %q)", w.Code, w.Body.String())
	}
	if got := decodeBody(t, w)["error"]; got != "no window in http-only mode" {
		t.Fatalf("error = %v, want %q", got, "no window in http-only mode")
	}
	if show, _ := ctl.snapshot(); show != 0 {
		t.Fatalf("ShowWindow called in http-only mode: %d", show)
	}
}
