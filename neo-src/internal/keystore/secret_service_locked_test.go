//go:build linux && !android

// secret_service_locked_test.go —— 锁定态错误语义的单测(不依赖 D-Bus)。
//
// 背景:启动 fail-fast(bootstrapKeystore)只认 ErrUnavailable,这是
// cmd/server 的 TestCurrentKeystoreUnavailableErrorCarriesGuidance 在
// 「密钥服务在线但集合锁定」的环境里也会跑的契约。锁定态若只链
// ErrLocked,那条契约就只在「服务不存在」的环境里成立 —— 真实用户把
// 密钥环锁上时反而拿不到 §9 指引。

package keystore

import (
	"errors"
	"strings"
	"testing"
)

// TestLockedErrorCarriesBothSentinelsAndGuidance 断言锁定态错误同时链到
// ErrUnavailable 与 ErrLocked,并自带可操作指引。
func TestLockedErrorCarriesBothSentinelsAndGuidance(t *testing.T) {
	err := lockedErr("用户取消了系统密钥环解锁,密钥环仍处于锁定状态")

	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("锁定态应链到 ErrUnavailable(启动 fail-fast 只认这个哨兵): %v", err)
	}
	if !errors.Is(err, ErrLocked) {
		t.Errorf("锁定态应链到 ErrLocked(用于区分「能解锁就有救」): %v", err)
	}

	msg := err.Error()
	for _, want := range []string{
		"解锁登录密钥环",
		"gnome-keyring-daemon --daemonize --components=secrets",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("错误文案缺少可操作指引 %q: %s", want, msg)
		}
	}
}
