//go:build !windows

package webview

import (
	"os"
	"syscall"
	"testing"
	"time"
)

// TestInstallSignalTerminateDispatchesToMainThread 钉住 C1 的信号路径：
// 收到 SIGTERM 时，信号 goroutine 只能把「终止」经 Dispatch 排给主线程，
// 不能直接调 Terminate，且主线程执行回调后 Terminate 恰好发生在主线程里。
func TestInstallSignalTerminateDispatchesToMainThread(t *testing.T) {
	f := &fakeWindow{}
	stop := installSignalTerminate(f)
	defer stop()

	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatalf("kill self with SIGTERM: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		dispatched, _, _ := f.state()
		if dispatched >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("SIGTERM 后 2s 内没有调用 Dispatch")
		}
		time.Sleep(5 * time.Millisecond)
	}

	if _, terminated, _ := f.state(); terminated {
		t.Fatal("主循环还没泵（pump）回调，Terminate 就已经被调用了 —— 必须在 Dispatch 回调里调用")
	}

	f.pump()
	if _, terminated, inDispatch := f.state(); !terminated || !inDispatch {
		t.Fatalf("pump 后 terminated=%v terminatedInDispatch=%v, want true/true", terminated, inDispatch)
	}
}

// TestInstallSignalPresentActivatesWindow 钉住 SIGUSR2 → 激活窗口路径：
// 收到 SIGUSR2 时把「把窗口带到前台」经 Dispatch 排到主线程，不终止窗口
// 主循环；之后的 SIGTERM 仍然正常终止窗口。
func TestInstallSignalPresentActivatesWindow(t *testing.T) {
	f := &fakeWindow{}
	presented := 0
	orig := presentWindowFn
	t.Cleanup(func() { presentWindowFn = orig })
	presentWindowFn = func(windowControl) func() {
		return func() { presented++ }
	}

	stop := installSignalTerminate(f)
	defer stop()

	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR2); err != nil {
		t.Fatalf("kill self with SIGUSR2: %v", err)
	}
	waitForDispatches(t, f, 1)

	if _, terminated, _ := f.state(); terminated {
		t.Fatal("SIGUSR2 不应终止窗口主循环")
	}
	f.pump()
	if presented != 1 {
		t.Fatalf("激活回调执行次数 = %d, want 1", presented)
	}
	if _, terminated, _ := f.state(); terminated {
		t.Fatal("激活回调执行后窗口被终止了")
	}

	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatalf("kill self with SIGTERM: %v", err)
	}
	waitForDispatches(t, f, 2)
	f.pump()
	if _, terminated, inDispatch := f.state(); !terminated || !inDispatch {
		t.Fatalf("SIGTERM 后 terminated=%v terminatedInDispatch=%v, want true/true", terminated, inDispatch)
	}
}

// waitForDispatches 轮询直到 fakeWindow 至少收到 want 次 Dispatch。
func waitForDispatches(t *testing.T, f *fakeWindow, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		dispatched, _, _ := f.state()
		if dispatched >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("2s 内没有收到第 %d 次 Dispatch（当前 %d）", want, dispatched)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
