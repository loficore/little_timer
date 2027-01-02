// 跨平台窗口控制辅助的测试（不依赖 cgo / webview tag）。

package webview

import (
	"sync"
	"testing"
)

// fakeWindow 模拟 webview.WebView 的 Dispatch/Terminate：
// Dispatch 只把回调排进“主线程队列”，pump 模拟主循环取出执行。
type fakeWindow struct {
	mu                   sync.Mutex
	dispatched           int
	terminated           bool
	terminatedInDispatch bool
	inDispatch           bool
	queued               []func()
}

func (f *fakeWindow) Dispatch(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dispatched++
	f.queued = append(f.queued, fn)
}

func (f *fakeWindow) Terminate() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.terminated = true
	f.terminatedInDispatch = f.inDispatch
}

// pump 在主线程上执行所有已排队的回调。
func (f *fakeWindow) pump() {
	for {
		f.mu.Lock()
		if len(f.queued) == 0 {
			f.mu.Unlock()
			return
		}
		fn := f.queued[0]
		f.queued = f.queued[1:]
		f.inDispatch = true
		f.mu.Unlock()
		fn()
		f.mu.Lock()
		f.inDispatch = false
		f.mu.Unlock()
	}
}

func (f *fakeWindow) state() (dispatched int, terminated, terminatedInDispatch bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dispatched, f.terminated, f.terminatedInDispatch
}

// TestTerminateOnMainThreadGoesThroughDispatch 钉住 C1：
// Terminate 不能从信号 goroutine 直接调用（Windows 上 PostQuitMessage 会
// 投到调用线程的消息队列，主循环永远收不到），必须经 Dispatch 投到主线程。
func TestTerminateOnMainThreadGoesThroughDispatch(t *testing.T) {
	f := &fakeWindow{}
	terminateOnMainThread(f)

	dispatched, terminated, _ := f.state()
	if terminated {
		t.Fatal("Terminate 被直接调用；必须经 Dispatch 投到主线程执行")
	}
	if dispatched != 1 {
		t.Fatalf("Dispatch 调用次数 = %d, want 1", dispatched)
	}

	f.pump()
	_, terminated, inDispatch := f.state()
	if !terminated || !inDispatch {
		t.Fatalf("pump 后 terminated=%v terminatedInDispatch=%v, want true/true", terminated, inDispatch)
	}
}

// TestMissingDisplay 钉住 I2 的最小防护：Linux 且 DISPLAY/WAYLAND_DISPLAY
// 均未设置时必然无显示（gtk_init_check 会失败，创建出的底层句柄为 nil）。
func TestMissingDisplay(t *testing.T) {
	cases := []struct {
		name string
		goos string
		env  map[string]string
		want bool
	}{
		{name: "linux headless", goos: "linux", env: nil, want: true},
		{name: "linux empty env", goos: "linux", env: map[string]string{"DISPLAY": "", "WAYLAND_DISPLAY": ""}, want: true},
		{name: "linux x11", goos: "linux", env: map[string]string{"DISPLAY": ":0"}, want: false},
		{name: "linux wayland", goos: "linux", env: map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, want: false},
		{name: "windows", goos: "windows", env: nil, want: false},
		{name: "darwin", goos: "darwin", env: nil, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(k string) string { return tc.env[k] }
			if got := missingDisplay(tc.goos, getenv); got != tc.want {
				t.Fatalf("missingDisplay(%q) = %v, want %v", tc.goos, got, tc.want)
			}
		})
	}
}
