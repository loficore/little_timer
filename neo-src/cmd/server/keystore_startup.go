// keystore_startup.go —— 启动期的主密钥就绪保证(平台无关代码,安卓与桌面共用)。
//
// 两个职责,都只被安卓的 bootWails 调用(桌面走 bootstrapKeystore 的
// fail-fast 语义,不受这里影响):
//
//  1. waitKeystoreReady —— 等平台 keystore 通道就绪。
//     安卓的 JNI keystore 桥是在 Java 侧 nativeInit 返回**之后**才注册的
//     (WailsBridge.initialize → nativeKeystoreInit),而 bootWails 恰由
//     nativeInit 起 goroutine 执行 —— 两者并发。若在桥就绪前构造凭据存储,
//     HasMasterKey 只会得到"桥未注册",而 SecretStorage 会把这个"状态未知"
//     永久记成 loadFailure(本进程内不可恢复):用户看到"凭据不可用",
//     而环境其实完全正常。显式等到就绪,消除该竞态。
//
//  2. ensureMasterKeyIfAbsent —— 盘上没有既有 secret blob 时确保主密钥已托管。
//     安卓的硬件 alias 不会随进程启动自动出现(EnsureMasterKey 的调用点只有
//     桌面 bootstrapKeystore 与重置接口),所以启动期就要把它建好。
//
// package main 的共享文件:不放 build tag,是为了让这段逻辑能在普通
// (非安卓)构建里被单测覆盖 —— 安卓构建产物无法在本机运行验证。
package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"little-timer/internal/keystore"
)

// 安卓启动期等待 keystore 通道就绪的上限与探测间隔。
//
// 上限取 5s：JNI 桥的注册紧跟 nativeInit（同一个 Java 方法内，毫秒级），
// 5s 是"绝不启动"与"最多白等 5s"之间的折中 —— 桥真的没注册时（Java 侧
// 异常），凭据不可用但 App 仍要能用（计时、习惯等与凭据无关的功能）。
// 再长就会拖慢首屏：bootWails 卡在这里时 Wails App 尚未创建，WebView
// 拿不到页面。
const (
	keystoreReadyTimeout  = 5 * time.Second
	keystoreReadyInterval = 50 * time.Millisecond
)

// waitKeystoreReady 轮询 ks.Available() 直到就绪或超时。
//
// 返回最后一次探测的错误(带超时信息),调用方据此决定是继续启动还是中止。
// ks 为 nil(平台实现未注册)直接报错 —— 那是构建/注册问题,不是"再等等"。
func waitKeystoreReady(ks keystore.Keystore, timeout, interval time.Duration) error {
	if ks == nil {
		return errors.New("platform keystore not registered")
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		lastErr = ks.Available()
		if lastErr == nil {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("keystore not ready after %s: %w", timeout, lastErr)
		}
		time.Sleep(interval)
	}
}

// ensureMasterKeyIfAbsent 在盘上没有既有 secret blob 时确保主密钥已托管。
//
// 盘上**已有** blob 而主密钥不在托管里时绝不新建 key:那把新 key 解不开
// 既有 blob,用户看到的却是"重新填一次就能好" —— 而真正的出路是重置凭据
// (见 httpapp.App.ResetCredentials)。这条边界由 crypto.SecretStorage 的
// 载入失败态写路径拒绝共同守住。
func ensureMasterKeyIfAbsent(ks keystore.Keystore, secretPath string) error {
	if ks == nil {
		return errors.New("platform keystore not registered")
	}
	if _, err := os.Stat(secretPath); err == nil {
		return nil // 有既有 blob:不碰 key(见注释)。
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat secret blob: %w", err)
	}
	return ks.EnsureMasterKey()
}
