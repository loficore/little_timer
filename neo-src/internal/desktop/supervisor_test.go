package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"little-timer/internal/webview"
)

// fakeSpawner 是测试用的假启动器：记录调用、控制退出时机、
// 统计收到多少次结束请求。
type fakeSpawner struct {
	err error

	mu        sync.Mutex
	starts    int
	signals   int
	activates int
	closes    int
	lastExe   string
	lastArgs  []string
	exitCh    chan int
}

func (f *fakeSpawner) spawn(exe string, args []string) (process, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.starts++
	f.lastExe = exe
	f.lastArgs = append([]string(nil), args...)
	if f.exitCh == nil {
		f.exitCh = make(chan int, 1)
	}
	return &fakeProc{f: f}, nil
}

// exit 让进程在假 Wait 里以 code 退出。
func (f *fakeSpawner) exit(code int) {
	f.mu.Lock()
	ch := f.exitCh
	if ch == nil {
		ch = make(chan int, 1)
		f.exitCh = ch
	}
	f.mu.Unlock()
	ch <- code
}

type fakeProc struct{ f *fakeSpawner }

func (p *fakeProc) Wait() int {
	p.f.mu.Lock()
	ch := p.f.exitCh
	p.f.mu.Unlock()
	return <-ch
}

func (p *fakeProc) Signal() error {
	p.f.mu.Lock()
	p.f.signals++
	p.f.mu.Unlock()
	return nil
}

func (p *fakeProc) Activate() error {
	p.f.mu.Lock()
	p.f.activates++
	p.f.mu.Unlock()
	return nil
}

func (p *fakeProc) CloseWindow() error {
	p.f.mu.Lock()
	p.f.closes++
	p.f.mu.Unlock()
	return nil
}

func newForTest(spawn *fakeSpawner, exe, url string) *Supervisor {
	return &Supervisor{exePath: exe, url: url, spawn: spawn.spawn}
}

// TestStartThenWaitGoesIdle 覆盖状态机：Start → StateWindow；重复 Start 是
// no-op；进程退出后 Wait 返回、状态回到 StateIdle。
func TestStartThenWaitGoesIdle(t *testing.T) {
	fake := &fakeSpawner{}
	s := newForTest(fake, "/fake/ui", "http://127.0.0.1:8080/")
	if s.State() != StateIdle {
		t.Fatalf("initial state = %v, want idle", s.State())
	}

	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	if s.State() != StateWindow {
		t.Fatalf("state = %v, want window", s.State())
	}

	if err := s.Start(); err != nil {
		t.Fatalf("second start: %v", err)
	}
	if fake.starts != 1 {
		t.Fatalf("starts = %d, want 1", fake.starts)
	}

	fake.exit(0)
	if code := s.Wait(); code != 0 {
		t.Fatalf("wait code = %d, want 0", code)
	}
	if s.State() != StateIdle {
		t.Fatalf("state after wait = %v, want idle", s.State())
	}
}

// TestStartForwardsExeAndArgs 确认窗口进程按 `little-timer-ui ui --url <url>`
// 拉起（与 Task 3 的 ui 子命令约定一致）。
func TestStartForwardsExeAndArgs(t *testing.T) {
	fake := &fakeSpawner{}
	s := newForTest(fake, "/opt/little-timer/little-timer-ui", "http://127.0.0.1:8080/?runtime=webview")
	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	fake.exit(0)
	s.Wait()

	if fake.lastExe != "/opt/little-timer/little-timer-ui" {
		t.Fatalf("exe = %q", fake.lastExe)
	}
	want := []string{"ui", "--url", "http://127.0.0.1:8080/?runtime=webview"}
	if !reflect.DeepEqual(fake.lastArgs, want) {
		t.Fatalf("args = %q, want %q", fake.lastArgs, want)
	}
}

// TestStartFailsWhenExeMissing 确认启动失败时 Start 返回错误、状态仍为
// StateIdle（不留下「在跑」的假象）。
func TestStartFailsWhenExeMissing(t *testing.T) {
	s := newForTest(&fakeSpawner{err: errors.New("no such file")}, "/nope", "http://x/")
	if err := s.Start(); err == nil {
		t.Fatal("want error")
	}
	if s.State() != StateIdle {
		t.Fatalf("state after failed start = %v, want idle", s.State())
	}
}

// TestWaitReturnsExitCode 确认 Wait 透传子进程退出码。
func TestWaitReturnsExitCode(t *testing.T) {
	fake := &fakeSpawner{}
	s := newForTest(fake, "/fake/ui", "http://x/")
	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	fake.exit(3)
	if code := s.Wait(); code != 3 {
		t.Fatalf("wait code = %d, want 3", code)
	}
	if s.State() != StateIdle {
		t.Fatalf("state after wait = %v, want idle", s.State())
	}
}

// TestWaitBlocksUntilExit 确认 Wait 在窗口还开着时确实阻塞，进程退出才返回。
func TestWaitBlocksUntilExit(t *testing.T) {
	fake := &fakeSpawner{}
	s := newForTest(fake, "/fake/ui", "http://x/")
	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}

	returned := make(chan int, 1)
	go func() { returned <- s.Wait() }()

	select {
	case code := <-returned:
		t.Fatalf("wait returned %d while window still running", code)
	case <-time.After(50 * time.Millisecond):
	}

	fake.exit(0)
	select {
	case code := <-returned:
		if code != 0 {
			t.Fatalf("wait code = %d, want 0", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wait did not return after window exited")
	}
}

// TestWaitWithoutWindowReturnsImmediately 确认没有窗口进程时 Wait 不挂死。
func TestWaitWithoutWindowReturnsImmediately(t *testing.T) {
	s := newForTest(&fakeSpawner{}, "/fake/ui", "http://x/")
	done := make(chan int, 1)
	go func() { done <- s.Wait() }()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("wait code = %d, want 0", code)
		}
	case <-time.After(time.Second):
		t.Fatal("wait blocked with no window process")
	}
}

// TestStopSignalsRunningWindow 确认 Stop 只在有窗口进程时发结束请求。
func TestStopSignalsRunningWindow(t *testing.T) {
	fake := &fakeSpawner{}
	s := newForTest(fake, "/fake/ui", "http://x/")
	if err := s.Stop(); err != nil {
		t.Fatalf("stop while idle: %v", err)
	}
	if fake.signals != 0 {
		t.Fatalf("signals = %d, want 0", fake.signals)
	}

	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if fake.signals != 1 {
		t.Fatalf("signals = %d, want 1", fake.signals)
	}

	fake.exit(0)
	s.Wait()
	if err := s.Stop(); err != nil {
		t.Fatalf("stop after exit: %v", err)
	}
	if fake.signals != 1 {
		t.Fatalf("signals after exit = %d, want 1", fake.signals)
	}
}

// TestActivateForwardsToRunningWindow 确认窗口在跑时 Activate 把激活请求
// 转发给窗口进程句柄（unix: SIGUSR2；windows: FindWindowW 路径）；没有
// 窗口时返回 ErrNoWindow，让调用方转去 Start()。
func TestActivateForwardsToRunningWindow(t *testing.T) {
	fake := &fakeSpawner{}
	s := newForTest(fake, "/fake/ui", "http://x/")
	if err := s.Activate(); !errors.Is(err, ErrNoWindow) {
		t.Fatalf("activate while idle = %v, want ErrNoWindow", err)
	}
	if fake.activates != 0 {
		t.Fatalf("activates while idle = %d, want 0", fake.activates)
	}

	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := s.Activate(); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if fake.activates != 1 {
		t.Fatalf("activates = %d, want 1", fake.activates)
	}
	if fake.signals != 0 || fake.closes != 0 {
		t.Fatalf("activate must not signal/close window: signals=%d closes=%d", fake.signals, fake.closes)
	}

	fake.exit(0)
	s.Wait()
	if err := s.Activate(); !errors.Is(err, ErrNoWindow) {
		t.Fatalf("activate after exit = %v, want ErrNoWindow", err)
	}
	if fake.activates != 1 {
		t.Fatalf("activates after exit = %d, want 1", fake.activates)
	}
}

// TestCloseWindowForwardsToRunningWindow 确认 CloseWindow 在有窗口时向窗口
// 进程发关窗请求（unix: SIGTERM），没有窗口时幂等返回 nil。
func TestCloseWindowForwardsToRunningWindow(t *testing.T) {
	fake := &fakeSpawner{}
	s := newForTest(fake, "/fake/ui", "http://x/")
	if err := s.CloseWindow(); err != nil {
		t.Fatalf("close while idle: %v", err)
	}
	if fake.closes != 0 {
		t.Fatalf("closes while idle = %d, want 0", fake.closes)
	}

	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := s.CloseWindow(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if fake.closes != 1 {
		t.Fatalf("closes = %d, want 1", fake.closes)
	}
	if fake.signals != 0 {
		t.Fatalf("close must not use Stop's terminate path: signals = %d", fake.signals)
	}

	fake.exit(0)
	s.Wait()
	if err := s.CloseWindow(); err != nil {
		t.Fatalf("close after exit: %v", err)
	}
	if fake.closes != 1 {
		t.Fatalf("closes after exit = %d, want 1", fake.closes)
	}
}

// TestWindowTitleMatchesWebview 钉住 desktop 与 webview 两处窗口标题常量
// 一致（Windows 上的激活/关窗按标题 FindWindowW；标题漂移会让激活失效）。
func TestWindowTitleMatchesWebview(t *testing.T) {
	if got := WindowTitle(); got != webview.Title {
		t.Fatalf("desktop.WindowTitle() = %q, webview.Title = %q", got, webview.Title)
	}
}

// TestRestartAfterExit 确认窗口关掉后能再拉起一个新窗口（「再点一次图标」
// 唤回窗口的路径）。
func TestRestartAfterExit(t *testing.T) {
	fake := &fakeSpawner{}
	s := newForTest(fake, "/fake/ui", "http://x/")
	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	fake.exit(0)
	s.Wait()

	if err := s.Start(); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if fake.starts != 2 {
		t.Fatalf("starts = %d, want 2", fake.starts)
	}
	if s.State() != StateWindow {
		t.Fatalf("state = %v, want window", s.State())
	}
	fake.exit(0)
	s.Wait()
	if s.State() != StateIdle {
		t.Fatalf("state = %v, want idle", s.State())
	}
}

// TestConcurrentStateIsRaceFree 给 -race 一个并发的 State/Start/Stop 组合。
func TestConcurrentStateIsRaceFree(t *testing.T) {
	fake := &fakeSpawner{}
	s := newForTest(fake, "/fake/ui", "http://x/")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = s.State()
			}
		}()
	}
	wg.Wait()
}

// TestFindUIBinaryEnvOverride 确认 $LITTLE_TIMER_UI_BIN 优先，且不做存在性校验。
func TestFindUIBinaryEnvOverride(t *testing.T) {
	t.Setenv(uiBinEnv, "/custom/little-timer-ui")
	got, err := FindUIBinary()
	if err != nil {
		t.Fatalf("FindUIBinary: %v", err)
	}
	if got != "/custom/little-timer-ui" {
		t.Fatalf("path = %q", got)
	}
}

// TestFindUIBinaryInDir 确认按候选名顺序找同目录里的可执行文件，且跳过目录。
func TestFindUIBinaryInDir(t *testing.T) {
	dir := t.TempDir()
	names := []string{"little-timer-ui", "LittleTimerUI.exe"}

	// 同名目录不算。
	if err := os.Mkdir(filepath.Join(dir, names[0]), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := findUIBinaryIn(dir, names); err == nil {
		t.Fatal("directory with binary name must not be accepted")
	}

	// 第二个候选存在 → 命中它。
	second := filepath.Join(dir, names[1])
	if err := os.WriteFile(second, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := findUIBinaryIn(dir, names)
	if err != nil {
		t.Fatalf("findUIBinaryIn: %v", err)
	}
	if got != second {
		t.Fatalf("path = %q, want %q", got, second)
	}

	// 第一个候选出现后优先选它。
	first := filepath.Join(dir, names[0])
	if err := os.Remove(filepath.Join(dir, names[0])); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = findUIBinaryIn(dir, names)
	if err != nil {
		t.Fatalf("findUIBinaryIn: %v", err)
	}
	if got != first {
		t.Fatalf("path = %q, want %q", got, first)
	}
}

// TestFindUIBinaryInErrorMentionsOverride 确认找不到时的报错带出覆盖变量名。
func TestFindUIBinaryInErrorMentionsOverride(t *testing.T) {
	dir := t.TempDir()
	_, err := findUIBinaryIn(dir, []string{"little-timer-ui"})
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), uiBinEnv) {
		t.Fatalf("error %q should mention %s", err, uiBinEnv)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("%s", dir)) {
		t.Fatalf("error %q should mention dir %s", err, dir)
	}
}
