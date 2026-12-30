//go:build linux && !android

// keystore_linux.go —— linux 平台的 Keystore 实现:master key(32B)托管在
// (tag 带 `!android`:Go 把 GOOS=android 也视为满足 `linux`,而
// GOOS=android 由 keystore_android.go 注册后端,此处必须显式排除,
// 否则两个 init() 会先后覆盖 currentPlatform。)
// XDG Secret Service(org.freedesktop.secrets,D-Bus),数据加解密在进程内
// 用取回的 key 做 AES-256-GCM(blob = nonce(12)||ct||tag(16))。
// D-Bus 协议细节见 secret_service.go,包文档见 keystore.go。
//
// master key 仅在调用栈内存中短暂存在;本包无任何日志输出,key 不落日志。
//
// 进程内加解密与 master key 校验( sealBlob / unsealBlob / decodeMasterKey )
// 放在无 build tag 的 keystore_aes.go,与文件后端共用。

package keystore

import (
	"little-timer/internal/crypto"
)

func init() { currentPlatform = newLinuxKeystore() }

// linuxStore 是 Secret Service 后端的 Keystore 实现。无状态:每个操作新建
// D-Bus 客户端句柄(godbus 的 SessionBus 共享连接会自动复用 socket),
// 不缓存 master key。
type linuxStore struct{}

// newLinuxKeystore 返回 linux 平台 Keystore 实例。
func newLinuxKeystore() Keystore { return linuxStore{} }

// Name 返回 "secret-service",供 UI/日志区分后端。
func (linuxStore) Name() string { return "secret-service" }

// Available 探测 session bus 上 org.freedesktop.secrets 是否可达
// (必要时尝试 D-Bus 激活)。失败带 §9 sway 指引文案。
func (linuxStore) Available() error {
	svc, err := dialSecretService()
	if err != nil {
		return err
	}
	// 只查 bus name 是不够的：daemon 在线但默认集合锁定时，bus name 明明在，
	// 可所有凭据操作都会失败。启动 fail-fast（spec §9）要拦的正是这种
	// "半可用"状态 —— 放它过去，报错会拖到第一次读/写凭据才炸，且文案
	// 指向用户而不是环境。
	return svc.probeCollectionUsable()
}

// HasMasterKey 报告密钥环中是否已存在 master key item;item 被锁定也算存在。
func (linuxStore) HasMasterKey() (bool, error) {
	svc, err := dialSecretService()
	if err != nil {
		return false, err
	}
	_, found, _, err := svc.searchMasterKey()
	if err != nil {
		return false, err
	}
	return found, nil
}

// EnsureMasterKey 幂等建立 item "application:little_timer/master_key":
// 已存在则跳过;否则生成 32 字节随机 key 存入默认集合。
func (l linuxStore) EnsureMasterKey() error {
	has, err := l.HasMasterKey()
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	svc, err := dialSecretService()
	if err != nil {
		return err
	}
	return svc.storeMasterKey(crypto.GenerateKey())
}

// Seal 取回 master key 后加密明文,返回 nonce(12)||ct||tag(16)。
// key 缺失返回 ErrNotFound;通道不可用返回 ErrUnavailable。
func (linuxStore) Seal(plaintext []byte) ([]byte, error) {
	key, err := masterKeyBytes()
	if err != nil {
		return nil, err
	}
	return sealBlob(plaintext, key)
}

// Unseal 取回 master key 后解密 Seal 产物;认证失败返回 ErrUnseal。
func (linuxStore) Unseal(blob []byte) ([]byte, error) {
	key, err := masterKeyBytes()
	if err != nil {
		return nil, err
	}
	return unsealBlob(blob, key)
}

// DeleteMasterKey 移除 master key item;不存在时幂等返回 nil。
func (linuxStore) DeleteMasterKey() error {
	svc, err := dialSecretService()
	if err != nil {
		return err
	}
	return svc.deleteMasterKey()
}

// Locked 报告默认密钥环(KWallet 的钱包 / gnome-keyring 的 login 集合)
// 当前是否锁定。锁定时所有凭据都读不出来,要等用户解锁。
//
// 没有默认集合(全新会话、从未建过密钥环)不算锁定 —— 那时缺的是 keyring
// 本身,不是"等用户解锁"。
func (linuxStore) Locked() (bool, error) {
	svc, err := dialSecretService()
	if err != nil {
		return false, err
	}
	return svc.defaultCollectionLocked()
}

// Unlock 触发桌面自己的解锁对话框并等它关掉。
//
// XDG Secret Service 的约定:集合锁定时 Service.Unlock 会交回一个
// org.freedesktop.Secret.Prompt 对象,调用它的 Prompt() 方法是让 daemon
// 弹出原生解锁界面的唯一途径(KDE 上即 KWallet 的钱包解锁框)。用户取消
// 对话框 → 集合仍锁定 → 返回包装 ErrLocked 的错误。
func (linuxStore) Unlock() error {
	svc, err := dialSecretService()
	if err != nil {
		return err
	}
	return svc.unlockDefaultCollection()
}

// masterKeyBytes 经 D-Bus 取回并校验 master key(缺失 → ErrNotFound)。
func masterKeyBytes() ([]byte, error) {
	svc, err := dialSecretService()
	if err != nil {
		return nil, err
	}
	key, err := svc.fetchMasterKey()
	if err != nil {
		return nil, err
	}
	if err := decodeMasterKey(key); err != nil {
		return nil, err
	}
	return key, nil
}
