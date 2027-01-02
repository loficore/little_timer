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
	"little-timer/internal/tray"
)

// fakeWindow 是可注入的 windowManager 假件，语义与 desktop.Supervisor 一致：
//   - Start 拉起「窗口」，State 变 StateWindow；
//   - Activate 没有窗口时返回 desktop.ErrNoWindow（与 Supervisor 一致）；
//   - CloseWindow 发关窗请求（假件只记计数，窗口退出由测试用 exit 模拟）；
//   - Wait 阻塞到当前窗口退出；没有窗口时立即返回上次退出码；
//   - exit 模拟窗口进程退出（不通知核心做任何额外动作）。
type fakeWindow struct {
	mu        sync.Mutex
	starts    int
	stops     int
	activates int
	closes    int
	url       string
	cur       chan int
	last      int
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

func (f *fakeWindow) Activate() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur == nil {
		return desktop.ErrNoWindow
	}
	f.activates++
	return nil
}

func (f *fakeWindow) CloseWindow() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur == nil {
		return nil // 与 Supervisor 一致：没有窗口时幂等 nil
	}
	f.closes++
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

func (f *fakeWindow) activateCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.activates
}

func (f *fakeWindow) closeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closes
}

// fakeTray 是可注入的 tray.Tray 假件：记录菜单项、激活回调与 Close 次数。
type fakeTray struct {
	mu         sync.Mutex
	items      []tray.Item
	activate   func()
	closeCalls int
}

var _ tray.Tray = (*fakeTray)(nil)

func (f *fakeTray) SetItems(items []tray.Item) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]tray.Item, len(items))
	copy(cp, items)
	f.items = cp
}

func (f *fakeTray) OnActivate(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.activate = fn
}

func (f *fakeTray) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closeCalls++
}

func (f *fakeTray) snapshot() []tray.Item {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make([]tray.Item, len(f.items))
	copy(cp, f.items)
	return cp
}

func (f *fakeTray) item(label string) (tray.Item, bool) {
	for _, it := range f.snapshot() {
		if it.Label == label {
			return it, true
		}
	}
	return tray.Item{}, false
}

func (f *fakeTray) activateFunc() func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.activate
}

func (f *fakeTray) closeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closeCalls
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
	d.newTray = func() (tray.Tray, error) { return &fakeTray{}, nil }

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

// TestTrayItems —— trayItems 纯逻辑：三项文案/顺序、勾选态随窗口状态变化、
// 每项 Action 调对应回调。
func TestTrayItems(t *testing.T) {
	var opened, lightweight, quit int
	open := func() { opened++ }
	lw := func() { lightweight++ }
	q := func() { quit++ }

	running := trayItems(true, open, lw, q)
	if len(running) != 3 {
		t.Fatalf("window running: items = %d, want 3", len(running))
	}
	wantLabels := []string{"打开界面", "进入轻量模式", "退出"}
	for i, want := range wantLabels {
		if running[i].Label != want {
			t.Errorf("item %d label = %q, want %q", i, running[i].Label, want)
		}
		if running[i].Action == nil {
			t.Errorf("item %d (%s) Action is nil", i, running[i].Label)
		}
	}
	if running[1].Checked {
		t.Error("window running: 进入轻量模式 Checked = true, want false")
	}
	if running[0].Checked || running[2].Checked {
		t.Error("window running: 打开界面/退出 不应带勾选态")
	}

	idle := trayItems(false, open, lw, q)
	if len(idle) != 3 {
		t.Fatalf("window idle: items = %d, want 3", len(idle))
	}
	if !idle[1].Checked {
		t.Error("window idle: 进入轻量模式 Checked = false, want true (轻量模式生效)")
	}
	if idle[0].Checked || idle[2].Checked {
		t.Error("window idle: 打开界面/退出 不应带勾选态")
	}

	for _, it := range running {
		it.Action()
	}
	if opened != 1 || lightweight != 1 || quit != 1 {
		t.Errorf("actions invoked: open=%d lightweight=%d quit=%d, want 1/1/1", opened, lightweight, quit)
	}
}

// TestShowWindowActivatesRunningWindow —— Review Focus #3：窗口已在时
// ShowWindow 只激活（Activate），不拉起第二个窗口进程；窗口退出后才 Start。
func TestShowWindowActivatesRunningWindow(t *testing.T) {
	fw := &fakeWindow{}
	ctl := &desktopControl{mode: "webview", stopCh: make(chan struct{}, 1), wm: fw}

	if err := ctl.ShowWindow(); err != nil {
		t.Fatalf("first ShowWindow: %v", err)
	}
	if fw.startCount() != 1 {
		t.Fatalf("starts after first ShowWindow = %d, want 1", fw.startCount())
	}

	if err := ctl.ShowWindow(); err != nil {
		t.Fatalf("second ShowWindow: %v", err)
	}
	if fw.startCount() != 1 {
		t.Errorf("starts after second ShowWindow = %d, want 1 (must activate, not spawn)", fw.startCount())
	}
	if fw.activateCount() != 1 {
		t.Errorf("activate calls = %d, want 1", fw.activateCount())
	}

	// 窗口退出后再 ShowWindow → 重新拉起。
	fw.exit(0)
	if err := ctl.ShowWindow(); err != nil {
		t.Fatalf("ShowWindow after exit: %v", err)
	}
	if fw.startCount() != 2 {
		t.Errorf("starts after window exit = %d, want 2", fw.startCount())
	}
}

// TestEnterLightweightClosesWindow —— EnterLightweight 关掉窗口（CloseWindow，
// 不结束核心）；没有窗口时幂等不报错。
func TestEnterLightweightClosesWindow(t *testing.T) {
	fw := &fakeWindow{}
	ctl := &desktopControl{mode: "webview", stopCh: make(chan struct{}, 1), wm: fw}

	// 没有窗口：幂等 nil。
	if err := ctl.EnterLightweight(); err != nil {
		t.Fatalf("EnterLightweight with no window: %v", err)
	}
	if err := ctl.ShowWindow(); err != nil {
		t.Fatalf("ShowWindow: %v", err)
	}
	if err := ctl.EnterLightweight(); err != nil {
		t.Fatalf("EnterLightweight with window: %v", err)
	}
	if fw.closeCount() != 1 {
		t.Errorf("CloseWindow calls = %d, want 1", fw.closeCount())
	}
	// 窗口退出后仍不报错。
	fw.exit(0)
	if err := ctl.EnterLightweight(); err != nil {
		t.Errorf("EnterLightweight after window exit: %v", err)
	}
	if fw.State() != desktop.StateIdle {
		t.Errorf("state = %v, want idle", fw.State())
	}
}

// TestNoTrayFlagSkipsTrayCreation —— --no-tray：webview 形态也不建托盘。
func TestNoTrayFlagSkipsTrayCreation(t *testing.T) {
	opts := testServeOptions(t, false)
	opts.NoTray = true
	fake := &fakeWindow{}
	d := defaultServerDeps()
	d.newWindow = func(url string) (windowManager, error) { fake.url = url; return fake, nil }
	d.newTray = func() (tray.Tray, error) {
		t.Error("--no-tray must not create a tray")
		return &fakeTray{}, nil
	}

	rs := startTestServer(t, opts, d, func(info instance.Info) bool { return info.Token != "" })
	waitFor(t, "window start", 2*time.Second, func() bool { return fake.State() == desktop.StateWindow })
	rs.stop(t)
}

// TestHTTPOnlyNeverCreatesTray —— http-only 形态不建托盘。
func TestHTTPOnlyNeverCreatesTray(t *testing.T) {
	opts := testServeOptions(t, true)
	d := defaultServerDeps()
	d.newTray = func() (tray.Tray, error) {
		t.Error("http-only mode must not create a tray")
		return &fakeTray{}, nil
	}

	rs := startTestServer(t, opts, d, func(info instance.Info) bool { return info.Token != "" })
	rs.stop(t)
}

// TestTrayUnavailableDoesNotBlockCore —— 托盘宿主不可用：核心照常启动、
// 服务、能 stop，窗口照常拉起。
func TestTrayUnavailableDoesNotBlockCore(t *testing.T) {
	opts := testServeOptions(t, false)
	fake := &fakeWindow{}
	d := defaultServerDeps()
	d.newWindow = func(url string) (windowManager, error) { fake.url = url; return fake, nil }
	d.newTray = func() (tray.Tray, error) {
		return nil, errors.New("tray: no org.kde.StatusNotifierWatcher on session bus")
	}

	rs := startTestServer(t, opts, d, func(info instance.Info) bool { return info.Token != "" })
	waitFor(t, "window start", 2*time.Second, func() bool { return fake.State() == desktop.StateWindow })
	if alive, err := instance.Probe(rs.info, 2*time.Second); err != nil || !alive {
		t.Fatalf("core not serving with tray unavailable: alive=%v err=%v", alive, err)
	}
	rs.stop(t)
}

// TestTrayMenuActionsAndStateSync —— 托盘菜单三项动作与状态同步：
//   - 窗口在跑时点「打开界面」只激活，不拉第二个窗口；
//   - 「进入轻量模式」关窗口；窗口退出后菜单勾选态同步刷新；
//   - 空闲时再点「进入轻量模式」幂等、不改状态；
//   - 左键激活（OnActivate）空闲时拉起窗口，菜单同步回未勾选；
//   - 「退出」走 /control/stop 同一路径，托盘被 Close、实例文件被删。
func TestTrayMenuActionsAndStateSync(t *testing.T) {
	opts := testServeOptions(t, false)
	fw := &fakeWindow{}
	ft := &fakeTray{}
	d := defaultServerDeps()
	d.newWindow = func(url string) (windowManager, error) { fw.url = url; return fw, nil }
	d.newTray = func() (tray.Tray, error) { return ft, nil }

	rs := startTestServer(t, opts, d, func(info instance.Info) bool { return info.Token != "" })

	// 初始：窗口已拉起，菜单已同步（进入轻量模式未勾选）。
	waitFor(t, "window running + tray synced", 3*time.Second, func() bool {
		it, ok := ft.item(trayLabelLightweight)
		return fw.State() == desktop.StateWindow && ok && !it.Checked
	})
	if items := ft.snapshot(); len(items) != 3 {
		t.Fatalf("tray items = %d, want 3", len(items))
	}

	// 1. 窗口在跑时点「打开界面」→ 激活已有窗口，不拉第二个。
	open, ok := ft.item(trayLabelOpen)
	if !ok || open.Action == nil {
		t.Fatal("tray 打开界面 item missing or has nil Action")
	}
	open.Action()
	if fw.activateCount() != 1 {
		t.Errorf("activate calls = %d, want 1", fw.activateCount())
	}
	if fw.startCount() != 1 {
		t.Errorf("window starts = %d, want 1 (open must activate, not spawn)", fw.startCount())
	}

	// 2. 点「进入轻量模式」→ 关窗口请求。
	lw, ok := ft.item(trayLabelLightweight)
	if !ok || lw.Action == nil {
		t.Fatal("tray 进入轻量模式 item missing or has nil Action")
	}
	lw.Action()
	if fw.closeCount() != 1 {
		t.Errorf("CloseWindow calls = %d, want 1", fw.closeCount())
	}
	// 窗口进程真的退出 → 菜单同步为勾选（轻量模式生效）。
	fw.exit(0)
	waitFor(t, "tray synced to lightweight (checked)", 2*time.Second, func() bool {
		it, ok := ft.item(trayLabelLightweight)
		return ok && it.Checked
	})

	// 3. 已经空闲时再点「进入轻量模式」→ 幂等，不改状态。
	lw2, _ := ft.item(trayLabelLightweight)
	lw2.Action()
	if fw.State() != desktop.StateIdle {
		t.Errorf("state after lightweight when idle = %v, want idle", fw.State())
	}
	if got := fw.closeCount(); got != 1 {
		t.Errorf("CloseWindow calls with no window = %d, want 1 (idempotent nil)", got)
	}
	time.Sleep(100 * time.Millisecond) // 给可能错误的通知留时间
	if it, _ := ft.item(trayLabelLightweight); !it.Checked {
		t.Error("轻量模式 Checked 在空闲时被改回未勾选")
	}

	// 4. 左键激活（OnActivate）在空闲时拉起窗口，菜单同步回未勾选。
	activate := ft.activateFunc()
	if activate == nil {
		t.Fatal("tray OnActivate was not registered")
	}
	activate()
	waitFor(t, "window restarted from tray activate", 2*time.Second, func() bool {
		return fw.State() == desktop.StateWindow && fw.startCount() == 2
	})
	waitFor(t, "tray synced back to window running", 2*time.Second, func() bool {
		it, ok := ft.item(trayLabelLightweight)
		return ok && !it.Checked
	})

	// 5. 「退出」→ 与 /control/stop 同一路径；托盘被 Close、实例文件被删。
	quit, ok := ft.item(trayLabelQuit)
	if !ok || quit.Action == nil {
		t.Fatal("tray 退出 item missing or has nil Action")
	}
	quit.Action()
	if err := rs.wait(t, 5*time.Second); err != nil {
		t.Fatalf("runServer returned error after tray quit: %v", err)
	}
	if ft.closeCount() == 0 {
		t.Error("tray.Close was not called on quit")
	}
	if _, err := instance.Read(instance.Path(opts.DBPath)); !errors.Is(err, instance.ErrNotFound) {
		t.Errorf("instance file still present after tray quit: %v", err)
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
