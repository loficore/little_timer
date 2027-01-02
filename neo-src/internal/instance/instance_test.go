package instance_test

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"little-timer/internal/instance"
)

func TestWriteReadRemove(t *testing.T) {
	p := filepath.Join(t.TempDir(), "instance.json")
	info := instance.Info{PID: 42, Port: 8080, Token: "tok", URL: "http://127.0.0.1:8080/"}
	if err := instance.Write(p, info); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := instance.Read(p)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got != info {
		t.Fatalf("got %+v want %+v", got, info)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %v err = %v", st.Mode().Perm(), err)
	}
	if err := instance.Remove(p); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := instance.Read(p); !errors.Is(err, instance.ErrNotFound) {
		t.Fatalf("read after remove err = %v, want ErrNotFound", err)
	}
}

func TestReadMissingIsNotFound(t *testing.T) {
	_, err := instance.Read(filepath.Join(t.TempDir(), "nope.json"))
	if !errors.Is(err, instance.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestReadCorruptIsNotFound(t *testing.T) {
	p := filepath.Join(t.TempDir(), "instance.json")
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := instance.Read(p); !errors.Is(err, instance.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestPathIsSiblingOfDB(t *testing.T) {
	if got, want := instance.Path("/data/dir/timer.db"), filepath.Join("/data/dir", "instance.json"); got != want {
		t.Fatalf("Path = %q, want %q", got, want)
	}
}

func TestRemoveMissingIsNil(t *testing.T) {
	if err := instance.Remove(filepath.Join(t.TempDir(), "nope.json")); err != nil {
		t.Fatalf("remove missing: %v", err)
	}
}

// portOf 从 httptest.Server URL 里取端口，供 instance.Probe/ShowWindow/Stop 使用。
func portOf(t *testing.T, raw string) int {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("port of %q: %v", raw, err)
	}
	return port
}

func TestProbe(t *testing.T) {
	var gotMethod, gotAuth, gotPath string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotAuth, gotPath = r.Method, r.Header.Get("Authorization"), r.URL.Path
		w.WriteHeader(status)
	}))
	defer srv.Close()

	info := instance.Info{Port: portOf(t, srv.URL), Token: "s3cret"}

	alive, err := instance.Probe(info, 2*time.Second)
	if err != nil || !alive {
		t.Fatalf("Probe = (%v, %v), want (true, nil)", alive, err)
	}
	if gotMethod != http.MethodGet || gotPath != "/control/ping" || gotAuth != "Bearer s3cret" {
		t.Fatalf("request = %s %s auth=%q", gotMethod, gotPath, gotAuth)
	}

	// 404（token 不符 / 端点不存在）→ 不是活实例，但不是传输错误。
	status = http.StatusNotFound
	alive, err = instance.Probe(info, 2*time.Second)
	if alive || err != nil {
		t.Fatalf("Probe on 404 = (%v, %v), want (false, nil)", alive, err)
	}
}

func TestProbeConnectionError(t *testing.T) {
	// 拿一个端口再立刻关掉：连接必然被拒。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	alive, err := instance.Probe(instance.Info{Port: port, Token: "tok"}, 500*time.Millisecond)
	if alive || err == nil {
		t.Fatalf("Probe dead port = (%v, %v), want (false, non-nil)", alive, err)
	}
}

func TestShowWindowAndStop(t *testing.T) {
	var gotMethod, gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotAuth, gotPath = r.Method, r.Header.Get("Authorization"), r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	info := instance.Info{Port: portOf(t, srv.URL), Token: "tok"}

	if err := instance.ShowWindow(info, 2*time.Second); err != nil {
		t.Fatalf("ShowWindow: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/control/show-window" || gotAuth != "Bearer tok" {
		t.Fatalf("show-window request = %s %s auth=%q", gotMethod, gotPath, gotAuth)
	}

	if err := instance.Stop(info, 2*time.Second); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/control/stop" || gotAuth != "Bearer tok" {
		t.Fatalf("stop request = %s %s auth=%q", gotMethod, gotPath, gotAuth)
	}
}

func TestShowWindowErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"no window in http-only mode"}`))
	}))
	defer srv.Close()

	err := instance.ShowWindow(instance.Info{Port: portOf(t, srv.URL), Token: "tok"}, 2*time.Second)
	if err == nil {
		t.Fatal("ShowWindow on 409 = nil, want error")
	}
	if !strings.Contains(err.Error(), "409") {
		t.Fatalf("err = %q, want status 409 mentioned", err)
	}
}
