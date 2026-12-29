// keystore_aes.go —— 进程内 AES-256-GCM 加解密与 master key 校验的公共实现。
//
// 不带 build tag:凡是 master key 可导出的后端(linux 的 Secret Service、
// 文件后端)都复用这里的三个函数,保证 blob 布局统一为
// nonce(12)||ct||tag(16),与 Android 的 iv||ct||tag 语义对齐。
//
// 密钥材料只在调用栈内存中短暂存在,本包不输出任何日志。

package keystore

import (
	"fmt"

	"little-timer/internal/crypto"
)

// sealBlob 用 AES-256-GCM 加密(key 必须 32B,nonce 由 crypto 包生成)。
func sealBlob(plaintext, key []byte) ([]byte, error) {
	blob, err := crypto.Encrypt(plaintext, key, crypto.GenerateNonce())
	if err != nil {
		return nil, fmt.Errorf("%w: seal 加密失败: %v", ErrUnseal, err)
	}
	return blob, nil
}

// unsealBlob 解密 Seal 产物;GCM 认证失败/blob 过短均映射为 ErrUnseal。
func unsealBlob(blob, key []byte) ([]byte, error) {
	plaintext, err := crypto.Decrypt(blob, key)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnseal, err)
	}
	return plaintext, nil
}

// decodeMasterKey 校验取回的 master key 长度。异常长度说明密钥托管被
// 外部重置/污染,按 ErrUnseal 报(所有历史 blob 将不可解)。
func decodeMasterKey(raw []byte) error {
	if len(raw) != crypto.AES256GCMKeySize {
		return fmt.Errorf("%w: master key 应为 %d 字节,实际 %d 字节(密钥环可能已被重置)",
			ErrUnseal, crypto.AES256GCMKeySize, len(raw))
	}
	return nil
}
