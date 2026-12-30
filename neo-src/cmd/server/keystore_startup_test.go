// keystore_startup_test.go —— 启动期凭据就绪保证的行为测试。
//
// 这段逻辑只在安卓构建里被调用（安卓真机在本机无法验证），所以它必须放在
// 无 build tag 的文件里 —— 否则单测永远跑不到它，等于没测。
package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"little-timer/internal/keystore"
)

// startupKeystore —— 可编程的 keystore 替身：Available 前 n 次失败后成功，
// 并记录 EnsureMasterKey / DeleteMasterKey 的调用。
type startupKeystore struct {
	availableErrs []error // 逐次返回；用尽后返回 nil
	alwaysFail    error   // 非 nil 时 Available 恒返回它
	calls         int
	ensureCalls   int
	deleteCalls   int
	ensureErr     error
}

var _ keystore.Keystore = (*startupKeystore)(nil)

func (s *startupKeystore) Name() string { return "startup-fake" }

func (s *startupKeystore) Available() error {
	s.calls++
	if s.alwaysFail != nil {
		return s.alwaysFail
	}
	if len(s.availableErrs) == 0 {
		return nil
	}
	err := s.availableErrs[0]
	s.availableErrs = s.availableErrs[1:]
	return err
}

func (s *startupKeystore) EnsureMasterKey() error {
	s.ensureCalls++
	return s.ensureErr
}

func (s *startupKeystore) HasMasterKey() (bool, error) { return true, nil }
func (s *startupKeystore) DeleteMasterKey() error      { s.deleteCalls++; return nil }
func (s *startupKeystore) Seal(plaintext []byte) ([]byte, error) {
	return append([]byte(nil), plaintext...), nil
}
func (s *startupKeystore) Unseal(blob []byte) ([]byte, error) {
	return append([]byte(nil), blob...), nil
}
func (s *startupKeystore) Locked() (bool, error) { return false, nil }
func (s *startupKeystore) Unlock() error         { return nil }

// TestWaitKeystoreReady_SucceedsAfterRetries 桥晚到时必须重试到就绪为止：
// 安卓的 JNI 桥注册紧跟 nativeInit，bootWails 与它并发。
func TestWaitKeystoreReady_SucceedsAfterRetries(t *testing.T) {
	ks := &startupKeystore{
		availableErrs: []error{errors.New("bridge 未注册"), errors.New("bridge 未注册")},
	}
	if err := waitKeystoreReady(ks, time.Second, time.Millisecond); err != nil {
		t.Fatalf("waitKeystoreReady: %v", err)
	}
	if ks.calls != 3 {
		t.Errorf("Available 调用次数 = %d, want 3（两次失败后第三次成功）", ks.calls)
	}
}

// TestWaitKeystoreReady_TimesOut 桥始终不可达时必须返回错误而不是死等。
func TestWaitKeystoreReady_TimesOut(t *testing.T) {
	ks := &startupKeystore{alwaysFail: errors.New("桥未注册")}
	err := waitKeystoreReady(ks, 20*time.Millisecond, time.Millisecond)
	if err == nil {
		t.Fatal("waitKeystoreReady 必须返回超时错误")
	}
}

// TestWaitKeystoreReady_NilKeystore 平台实现未注册时直接报错（不是"再等等"）。
func TestWaitKeystoreReady_NilKeystore(t *testing.T) {
	if err := waitKeystoreReady(nil, time.Second, time.Millisecond); err == nil {
		t.Fatal("nil keystore 必须报错")
	}
}

// TestEnsureMasterKeyIfAbsent_CreatesWhenNoBlob 新装（盘上没有 secret blob）
// 必须建主密钥 —— 安卓的硬件 alias 不会随启动自动出现。
func TestEnsureMasterKeyIfAbsent_CreatesWhenNoBlob(t *testing.T) {
	ks := &startupKeystore{}
	path := filepath.Join(t.TempDir(), "secret.db")

	if err := ensureMasterKeyIfAbsent(ks, path); err != nil {
		t.Fatalf("ensureMasterKeyIfAbsent: %v", err)
	}
	if ks.ensureCalls != 1 {
		t.Errorf("EnsureMasterKey 调用次数 = %d, want 1", ks.ensureCalls)
	}
	if ks.deleteCalls != 0 {
		t.Errorf("DeleteMasterKey 调用次数 = %d, want 0（不该删既有 key）", ks.deleteCalls)
	}
}

// TestEnsureMasterKeyIfAbsent_SkipsWhenBlobExists 盘上已有 blob 时**绝不**
// 新建主密钥：新 key 解不开既有 blob，用户看到的却是"重新填一次就能好"，
// 而真正的出路是重置凭据。
func TestEnsureMasterKeyIfAbsent_SkipsWhenBlobExists(t *testing.T) {
	ks := &startupKeystore{}
	path := filepath.Join(t.TempDir(), "secret.db")
	if err := os.WriteFile(path, []byte("LTMSEKv2blob"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if err := ensureMasterKeyIfAbsent(ks, path); err != nil {
		t.Fatalf("ensureMasterKeyIfAbsent: %v", err)
	}
	if ks.ensureCalls != 0 {
		t.Errorf("EnsureMasterKey 调用次数 = %d, want 0（既有 blob 时不得新建 key）", ks.ensureCalls)
	}
}

// TestEnsureMasterKeyIfAbsent_PropagatesEnsureError 建 key 失败必须透出，
// 让调用方能记录原因（而不是静默跳过）。
func TestEnsureMasterKeyIfAbsent_PropagatesEnsureError(t *testing.T) {
	ks := &startupKeystore{ensureErr: errors.New("boom")}
	path := filepath.Join(t.TempDir(), "secret.db")

	if err := ensureMasterKeyIfAbsent(ks, path); err == nil {
		t.Fatal("EnsureMasterKey 失败必须透出")
	}
}
