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
