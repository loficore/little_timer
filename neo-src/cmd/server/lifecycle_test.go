// Package main —— Task 6 生命周期（核心 + 窗口编排）的单元测试。
//
// 覆盖：
//   - TestSecondLaunchWakesRunningInstance：已有活实例 + webview 形态 →
//     只调 /control/show-window，本进程不监听端口、不起窗口、返回 nil；
//   - TestSecondLaunchHTTPOnlyDoesNotShowWindow：http-only 形态只打印 URL；
//   - TestStaleInstanceFileIsReplaced：陈旧 instance.json（探活连接错误）→
//     删除并接管，写新实例文件（Review Focus #2）；
//   - TestWindowExitDoesNotStopCore：窗口进程退出后核心仍在服务、实例文件
//     仍在，/control/show-window 能重新拉起窗口（Review Focus #3）；
//   - TestInstanceFileRemovedOnShutdown：stop 触发退出后实例文件被删；
//   - TestRunStopNoInstance：没有实例文件时 `stop` 报明确的错误。
//
// 通过 serverDeps 注入假件驱动 runServerWith —— 不需要真实窗口二进制；
// HTTP 监听用 127.0.0.1:0（内核分配端口），DB 与实例文件都落在 t.TempDir()。
package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"little-timer/internal/cli"
	"little-timer/internal/desktop"
	"little-timer/internal/instance"
)

// fakeWindow 是可注入的 windowManager 假件，语义与 desktop.Supervisor 一致：
//   - Start 拉起「窗口」，State 变 StateWindow；
//   - Wait 阻塞到当前窗口退出；没有窗口时立即返回上次退出码；
//   - exit 模拟窗口进程退出（不通知核心做任何额外动作）。
type fakeWindow struct {
	mu     sync.Mutex
	starts int
	stops  int
	url    string
	cur    chan int
	last   int
}

var _ windowManager = (*fakeWindow)(nil)

func (f *fakeWindow) Start() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur != nil {
		return nil // 与 Supervisor 一致：已在跑时 no-op
	}
	f.cur = make(chan int, 1)
	f.starts++
	return nil
}

func (f *fakeWindow) Stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	return nil
}

func (f *fakeWindow) Wait() int {
	f.mu.Lock()
	ch := f.cur
	last := f.last
	f.mu.Unlock()
	if ch == nil {
		return last
	}
	return <-ch
}

func (f *fakeWindow) State() desktop.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur != nil {
		return desktop.StateWindow
	}
	return desktop.StateIdle
}

// exit 模拟窗口进程退出。
func (f *fakeWindow) exit(code int) {
	f.mu.Lock()
	ch := f.cur
	f.cur = nil
	f.last = code
	f.mu.Unlock()
	if ch != nil {
		ch <- code
	}
}

func (f *fakeWindow) startCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts
}

// testServeOptions 在独立临时目录里组装一份可启动的 ServeOptions：
// file keystore 避开系统密钥环，端口 0 让内核分配。
func testServeOptions(t *testing.T, httpOnly bool) *cli.ServeOptions {
	t.Helper()
	dir := t.TempDir()
	return &cli.ServeOptions{
		HTTPOnly:   httpOnly,
		Host:       "127.0.0.1",
		Port:       0,
		DBPath:     filepath.Join(dir, "little_timer.db"),
		CORSOrigin: "*",
		Keystore:   "file",
		KeyFile:    filepath.Join(dir, "keystore.key"),
	}
}

func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// runningServer 追踪一个后台跑的 runServerWith。
type runningServer struct {
	errCh    chan error
	info     instance.Info
	opts     *cli.ServeOptions
	finished bool
	result   error
}

// startTestServer 在后台 goroutine 启动 runServerWith，等到实例文件可读且
// ready 条件成立（说明启动完成）后返回。
func startTestServer(t *testing.T, opts *cli.ServeOptions, d serverDeps, ready func(instance.Info) bool) *runningServer {
	t.Helper()
	errCh := make(chan error, 1)
	go func() { errCh <- runServerWith(opts, d) }()

	path := instance.Path(opts.DBPath)
	var (
		info     instance.Info
		lastErr  error
		deadline = time.Now().Add(10 * time.Second)
	)
	for {
		got, err := instance.Read(path)
		if err == nil && ready(got) {
			info = got
			break
		}
		lastErr = err
		if time.Now().After(deadline) {
			select {
			case runErr := <-errCh:
				t.Fatalf("server exited before instance file became ready: %v", runErr)
			default:
			}
			t.Fatalf("timed out waiting for instance file %s (last read err: %v)", path, lastErr)
		}
		time.Sleep(10 * time.Millisecond)
	}

	rs := &runningServer{errCh: errCh, info: info, opts: opts}
	t.Cleanup(func() {
		if rs.finished {
			return
		}
		_ = instance.Stop(rs.info, 2*time.Second)
		select {
		case <-rs.errCh:
		case <-time.After(5 * time.Second):
		}
	})
	return rs
}

// wait 等 runServerWith 返回并把错误交回测试。
func (rs *runningServer) wait(t *testing.T, timeout time.Duration) error {
	t.Helper()
	select {
	case err := <-rs.errCh:
		rs.finished = true
		rs.result = err
		return err
	case <-time.After(timeout):
		t.Fatalf("runServer did not return within %v", timeout)
		return nil
	}
}

// stop 通过 /control/stop 请求退出并等待 runServerWith 返回。
func (rs *runningServer) stop(t *testing.T) {
	t.Helper()
	if err := instance.Stop(rs.info, 2*time.Second); err != nil {
		t.Fatalf("instance.Stop: %v", err)
	}
	if err := rs.wait(t, 5*time.Second); err != nil {
		t.Fatalf("runServer returned error after stop: %v", err)
	}
}

// TestSecondLaunchWakesRunningInstance —— 第二次启动（webview 形态）探测到
// 活实例：调 ShowWindow 唤醒窗口、打印 URL、立即返回 nil；不监听端口、
// 不起窗口进程、不改写实例文件、不碰 keystore/DB。
func TestSecondLaunchWakesRunningInstance(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "little_timer.db")
	path := instance.Path(dbPath)
	live := instance.Info{PID: 4242, Port: 18181, Token: "live-token", URL: "http://127.0.0.1:18181/"}
	if err := instance.Write(path, live); err != nil {
		t.Fatalf("seed instance file: %v", err)
	}

	d := defaultServerDeps()
	var (
		probeCalls int
		probed     instance.Info
		showCalls  int
		shown      instance.Info
	)
	d.probe = func(info instance.Info, timeout time.Duration) (bool, error) {
		probeCalls++
		probed = info
		return true, nil
	}
	d.showWindowRPC = func(info instance.Info, timeout time.Duration) error {
		showCalls++
		shown = info
		return nil
	}
	d.listen = func(addr string) (net.Listener, error) {
		t.Errorf("second launch must not listen (addr=%s)", addr)
		return nil, errors.New("must not listen")
	}
	d.newWindow = func(url string) (windowManager, error) {
		t.Errorf("second launch must not spawn a window (url=%s)", url)
		return nil, errors.New("must not spawn window")
	}
	d.writeInstance = func(path string, info instance.Info) error {
		t.Errorf("second launch must not overwrite the live instance file")
		return errors.New("must not write")
	}
	d.removeInstance = func(path string) error {
		t.Errorf("second launch must not remove the live instance file")
		return errors.New("must not remove")
	}

	// 故意不填 keystore/DB 的有效配置：探测必须在 keystore/bootstrap 之前
	// 就短路返回（否则第二个进程会在没必要的 DB 初始化上浪费时间）。
	opts := &cli.ServeOptions{HTTPOnly: false, Host: "127.0.0.1", Port: 0, DBPath: dbPath, CORSOrigin: "*"}
	if err := runServerWith(opts, d); err != nil {
		t.Fatalf("runServerWith = %v, want nil (already running)", err)
	}
	if probeCalls != 1 {
		t.Errorf("probe calls = %d, want 1", probeCalls)
	}
	if probed != live {
		t.Errorf("probed info = %+v, want %+v", probed, live)
	}
	if showCalls != 1 || shown != live {
		t.Errorf("showWindow calls = %d (info=%+v), want 1 with %+v", showCalls, shown, live)
	}
	got, err := instance.Read(path)
	if err != nil {
		t.Fatalf("instance file unreadable after second launch: %v", err)
	}
	if got != live {
		t.Errorf("instance file was modified by second launch: %+v, want %+v", got, live)
	}
}

// TestSecondLaunchHTTPOnlyDoesNotShowWindow —— http-only 形态的活实例：
// 只打印「已在运行」URL，不调 ShowWindow，不监听端口。
func TestSecondLaunchHTTPOnlyDoesNotShowWindow(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "little_timer.db")
	path := instance.Path(dbPath)
	live := instance.Info{PID: 5151, Port: 18282, Token: "live-token", URL: "http://127.0.0.1:18282/"}
	if err := instance.Write(path, live); err != nil {
		t.Fatalf("seed instance file: %v", err)
	}

	d := defaultServerDeps()
	d.probe = func(instance.Info, time.Duration) (bool, error) { return true, nil }
	d.showWindowRPC = func(instance.Info, time.Duration) error {
		t.Errorf("http-only second launch must not call show-window")
		return nil
	}
	d.listen = func(string) (net.Listener, error) {
		t.Errorf("http-only second launch must not listen")
		return nil, errors.New("must not listen")
	}
	d.newWindow = func(string) (windowManager, error) {
		t.Errorf("http-only second launch must not spawn a window")
		return nil, errors.New("must not spawn window")
	}
	d.writeInstance = func(string, instance.Info) error {
		t.Errorf("http-only second launch must not overwrite instance file")
		return errors.New("must not write")
	}

	opts := &cli.ServeOptions{HTTPOnly: true, Host: "127.0.0.1", Port: 0, DBPath: dbPath, CORSOrigin: "*"}
	if err := runServerWith(opts, d); err != nil {
		t.Fatalf("runServerWith = %v, want nil", err)
	}
}

// TestStaleInstanceFileIsReplaced —— Review Focus #2：核心被 SIGKILL 后留下的
// instance.json，探活连接错误 → 删陈旧文件、正常启动、写新实例文件。
func TestStaleInstanceFileIsReplaced(t *testing.T) {
	opts := testServeOptions(t, true)
	path := instance.Path(opts.DBPath)
	stale := instance.Info{PID: 999999, Port: 1, Token: "stale-token", URL: "http://127.0.0.1:1/"}
	if err := instance.Write(path, stale); err != nil {
		t.Fatalf("seed stale instance file: %v", err)
	}

	d := defaultServerDeps()
	probeCalls := 0
	d.probe = func(info instance.Info, timeout time.Duration) (bool, error) {
		probeCalls++
		if info != stale {
			t.Errorf("probe info = %+v, want stale %+v", info, stale)
		}
		return false, fmt.Errorf("dial tcp 127.0.0.1:1: connect: connection refused")
	}

	rs := startTestServer(t, opts, d, func(info instance.Info) bool {
		return info.Token != "" && info.Token != stale.Token
	})
	if probeCalls != 1 {
		t.Errorf("probe calls = %d, want 1", probeCalls)
	}
	got := rs.info
	if got.PID != os.Getpid() {
		t.Errorf("new instance pid = %d, want current pid %d", got.PID, os.Getpid())
	}
	if got.Port == 0 || got.Port == stale.Port {
		t.Errorf("new instance port = %d, want a real kernel-assigned port", got.Port)
	}
	if len(got.Token) != 64 {
		t.Errorf("token length = %d, want 64 hex chars (32 random bytes)", len(got.Token))
	}
	if want := fmt.Sprintf("http://127.0.0.1:%d/", got.Port); got.URL != want {
		t.Errorf("instance url = %q, want %q", got.URL, want)
	}
	// 新实例真的在服务（token / 端点 / 鉴权都对）。
	if alive, err := instance.Probe(got, 2*time.Second); err != nil || !alive {
		t.Fatalf("probe new instance: alive=%v err=%v, want alive", alive, err)
	}
	rs.stop(t)
}

// TestWindowExitDoesNotStopCore —— Review Focus #3：窗口进程退出后核心继续
// 服务、实例文件还在；/control/show-window 能拉起新窗口。
func TestWindowExitDoesNotStopCore(t *testing.T) {
	opts := testServeOptions(t, false) // webview 形态
	fake := &fakeWindow{}
	d := defaultServerDeps()
	d.newWindow = func(url string) (windowManager, error) {
		fake.url = url
		return fake, nil
	}

	rs := startTestServer(t, opts, d, func(info instance.Info) bool {
		return info.Token != ""
	})
	waitFor(t, "initial window start", 2*time.Second, func() bool {
		return fake.State() == desktop.StateWindow
	})
	wantURL := fmt.Sprintf("http://127.0.0.1:%d/?runtime=webview", rs.info.Port)
	if fake.url != wantURL {
		t.Errorf("window url = %q, want %q", fake.url, wantURL)
	}

	// 用户关窗：窗口进程退出。
	fake.exit(0)
	waitFor(t, "window idle after exit", 2*time.Second, func() bool {
		return fake.State() == desktop.StateIdle
	})

	// 给「窗口退出若错误地触发核心退出」留出时间。
	time.Sleep(200 * time.Millisecond)

	if alive, err := instance.Probe(rs.info, 2*time.Second); err != nil || !alive {
		t.Fatalf("core stopped serving after window exit: alive=%v err=%v", alive, err)
	}
	path := instance.Path(opts.DBPath)
	if got, err := instance.Read(path); err != nil {
		t.Fatalf("instance file gone after window exit: %v", err)
	} else if got != rs.info {
		t.Errorf("instance file = %+v, want unchanged %+v", got, rs.info)
	}

	// 唤回窗口：/control/show-window 拉起新窗口，核心继续运行。
	if err := instance.ShowWindow(rs.info, 2*time.Second); err != nil {
		t.Fatalf("ShowWindow: %v", err)
	}
	waitFor(t, "window restarted via show-window", 2*time.Second, func() bool {
		return fake.State() == desktop.StateWindow
	})
	if starts := fake.startCount(); starts != 2 {
		t.Errorf("window starts = %d, want 2 (initial + show-window)", starts)
	}

	rs.stop(t)
}

// TestInstanceFileRemovedOnShutdown —— 收到 stop 信号后实例文件被删。
// 走 `stop` 子命令回调 runStop（读实例文件 → POST /control/stop）。
func TestInstanceFileRemovedOnShutdown(t *testing.T) {
	opts := testServeOptions(t, true)
	d := defaultServerDeps()
	rs := startTestServer(t, opts, d, func(info instance.Info) bool {
		return info.Token != ""
	})
	path := instance.Path(opts.DBPath)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("instance file missing while running: %v", err)
	}

	if err := runStop(path); err != nil {
		t.Fatalf("runStop: %v", err)
	}
	if err := rs.wait(t, 5*time.Second); err != nil {
		t.Fatalf("runServer returned error after stop: %v", err)
	}
	if _, err := instance.Read(path); !errors.Is(err, instance.ErrNotFound) {
		t.Fatalf("instance file should be removed on shutdown, Read err = %v", err)
	}
}

// TestRunStopNoInstance —— 没有实例文件时 runStop 返回明确错误。
func TestRunStopNoInstance(t *testing.T) {
	err := runStop(filepath.Join(t.TempDir(), "instance.json"))
	if err == nil {
		t.Fatal("runStop without instance file should error")
	}
	if !strings.Contains(err.Error(), "no running instance") {
		t.Errorf("runStop error = %q, want it to mention 'no running instance'", err)
	}
}
