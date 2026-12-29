// keystore_file_test.go —— 文件 keystore 后端的行为测试。
//
// 覆盖 master key 文件的落盘(权限 0600、父目录 0700)、Ensure 幂等、
// 密文往返与篡改检测,以及三类拒绝路径:权限过宽、格式不符、符号链接。
// 另有缺失 key(ErrNotFound)与删除后重建的用例。
//
// 纯本地逻辑,不依赖 D-Bus / 任何外部 daemon;用 t.TempDir() 隔离。

package keystore

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fileTestKey32 是固定的 32 字节测试密钥(仅测试用途,非真实密钥材料)。
var fileTestKey32 = []byte{
	0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17,
	0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f,
	0x20, 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27,
	0x28, 0x29, 0x2a, 0x2b, 0x2c, 0x2d, 0x2e, 0x2f,
}

// writeKeyFile 写一个指定权限的 master key 文件;perm 决定最终权限位。
func writeKeyFile(t *testing.T, path string, perm os.FileMode, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, perm); err != nil {
		t.Fatalf("写 key 文件 %s 失败: %v", path, err)
	}
	// WriteFile 的权限位受 umask 影响且对已存在文件不生效,显式 chmod 固定。
	if err := os.Chmod(path, perm); err != nil {
		t.Fatalf("chmod %s 失败: %v", path, err)
	}
}

// validKeyContent 返回一个合法 master key 文件的 JSON 内容。
func validKeyContent() []byte {
	return []byte(`{"version":1,"key":"` +
		base64.StdEncoding.EncodeToString(fileTestKey32) + `"}`)
}

// TestFileKeystore_Name 断言后端标识为 "file"。
func TestFileKeystore_Name(t *testing.T) {
	k := NewFileKeystore(filepath.Join(t.TempDir(), "keystore.key"))
	if got := k.Name(); got != "file" {
		t.Fatalf("Name() = %q, want %q", got, "file")
	}
}

// TestFileKeystore_EnsureMasterKeyCreates0600File 断言首次 EnsureMasterKey
// 建立 0600 的 key 文件与 0700 的父目录,且此后 HasMasterKey 为真。
func TestFileKeystore_EnsureMasterKeyCreates0600File(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "keystore.key")
	k := NewFileKeystore(path)
	if err := k.EnsureMasterKey(); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("perm=%o want 600", st.Mode().Perm())
	}
	has, err := k.HasMasterKey()
	if err != nil || !has {
		t.Fatalf("has=%v err=%v", has, err)
	}
	di, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("父目录 perm=%o want 700", di.Mode().Perm())
	}
}

// TestFileKeystore_EnsureMasterKeyIdempotent 断言重复 EnsureMasterKey
// 不改动已落盘的 key(不会每次生成新 key)。
func TestFileKeystore_EnsureMasterKeyIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keystore.key")
	k := NewFileKeystore(path)
	if err := k.EnsureMasterKey(); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := k.EnsureMasterKey(); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("两次 EnsureMasterKey 后 key 文件内容变了")
	}
}

// TestFileKeystore_SealRoundTripAndTamper 断言 Seal/Unseal 往返一致,
// 且密文被篡改后 Unseal 返回 ErrUnseal。
func TestFileKeystore_SealRoundTripAndTamper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keystore.key")
	k := NewFileKeystore(path)
	if err := k.EnsureMasterKey(); err != nil {
		t.Fatal(err)
	}
	plain := []byte("secret")
	blob, err := k.Seal(plain)
	if err != nil {
		t.Fatalf("Seal = %v, want nil", err)
	}
	got, err := k.Unseal(blob)
	if err != nil {
		t.Fatalf("Unseal = %v, want nil", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("Unseal(Seal(x)) = %q, want %q", got, plain)
	}
	bad := bytes.Clone(blob)
	bad[len(bad)-1] ^= 0x01
	if _, err := k.Unseal(bad); !errors.Is(err, ErrUnseal) {
		t.Fatalf("篡改后 Unseal err = %v, want errors.Is(ErrUnseal)", err)
	}
}

// TestFileKeystore_RejectsPermissiveFile 断言 group/other 可读的 key 文件
// 被拒绝(Available / EnsureMasterKey 均返回 ErrUnavailable),且不得被
// 静默重建。
func TestFileKeystore_RejectsPermissiveFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keystore.key")
	content := validKeyContent()
	writeKeyFile(t, path, 0o644, content)
	k := NewFileKeystore(path)

	if err := k.Available(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Available() err = %v, want errors.Is(ErrUnavailable)", err)
	}
	if err := k.EnsureMasterKey(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("EnsureMasterKey() err = %v, want errors.Is(ErrUnavailable)", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("被拒绝的 key 文件内容被改写")
	}
}

// TestFileKeystore_RejectsBadFormat 断言格式不合规的 key 文件被拒绝:
// 非 JSON、version != 1、key 不是合法 base64、key 长度不是 32 字节。
func TestFileKeystore_RejectsBadFormat(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(fileTestKey32)
	short := base64.StdEncoding.EncodeToString([]byte("short"))
	cases := []struct {
		name    string
		content string
	}{
		{"非JSON", "not json at all"},
		{"version不对", `{"version":2,"key":"` + good + `"}`},
		{"key非法base64", `{"version":1,"key":"!!!!"}`},
		{"key长度不对", `{"version":1,"key":"` + short + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "keystore.key")
			writeKeyFile(t, path, 0o600, []byte(tc.content))
			k := NewFileKeystore(path)

			if err := k.EnsureMasterKey(); err == nil {
				t.Fatalf("EnsureMasterKey() = nil, want error")
			}
			if err := k.Available(); err == nil {
				t.Fatalf("Available() = nil, want error")
			}
			// 格式不合规同样属于"通道不可用"与"密钥材料不可用"两种语义。
			if _, err := k.HasMasterKey(); !errors.Is(err, ErrUnavailable) ||
				!errors.Is(err, ErrUnseal) {
				t.Fatalf("HasMasterKey() err = %v, want errors.Is(ErrUnavailable) && errors.Is(ErrUnseal)", err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.content {
				t.Fatalf("被拒绝的 key 文件内容被改写")
			}
		})
	}
}

// TestFileKeystore_RejectsSymlink 断言指向别处的符号链接不被跟随。
func TestFileKeystore_RejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.key")
	writeKeyFile(t, real, 0o600, validKeyContent())
	link := filepath.Join(dir, "keystore.key")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("当前环境不支持创建符号链接: %v", err)
	}
	k := NewFileKeystore(link)
	if err := k.Available(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Available() err = %v, want errors.Is(ErrUnavailable)", err)
	}
	if err := k.EnsureMasterKey(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("EnsureMasterKey() err = %v, want errors.Is(ErrUnavailable)", err)
	}
}

// TestFileKeystore_MissingKey 断言 key 文件缺失时 HasMasterKey 为假,
// 且 Seal/Unseal 返回 ErrNotFound。
func TestFileKeystore_MissingKey(t *testing.T) {
	k := NewFileKeystore(filepath.Join(t.TempDir(), "keystore.key"))
	has, err := k.HasMasterKey()
	if err != nil {
		t.Fatalf("HasMasterKey() err = %v, want nil", err)
	}
	if has {
		t.Fatalf("HasMasterKey() = true, want false")
	}
	if _, err := k.Seal([]byte("x")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Seal() err = %v, want errors.Is(ErrNotFound)", err)
	}
	if _, err := k.Unseal([]byte("x")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Unseal() err = %v, want errors.Is(ErrNotFound)", err)
	}
}

// TestFileKeystore_EmptyPath 断言空路径被拒绝,不会在当前目录落下半成品。
func TestFileKeystore_EmptyPath(t *testing.T) {
	k := NewFileKeystore("")
	if err := k.Available(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Available() err = %v, want errors.Is(ErrUnavailable)", err)
	}
	if err := k.EnsureMasterKey(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("EnsureMasterKey() err = %v, want errors.Is(ErrUnavailable)", err)
	}
	if err := k.DeleteMasterKey(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("DeleteMasterKey() err = %v, want errors.Is(ErrUnavailable)", err)
	}
}

// TestFileKeystore_DeleteMasterKey 断言删除后 key 不存在,重复删除幂等,
// 再次 EnsureMasterKey 生成一把新 key。
func TestFileKeystore_DeleteMasterKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keystore.key")
	k := NewFileKeystore(path)
	if err := k.EnsureMasterKey(); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := k.DeleteMasterKey(); err != nil {
		t.Fatalf("DeleteMasterKey() err = %v, want nil", err)
	}
	has, err := k.HasMasterKey()
	if err != nil {
		t.Fatalf("HasMasterKey() err = %v, want nil", err)
	}
	if has {
		t.Fatalf("Delete 后 HasMasterKey() = true, want false")
	}
	if err := k.DeleteMasterKey(); err != nil {
		t.Fatalf("重复 DeleteMasterKey() err = %v, want nil", err)
	}
	if err := k.EnsureMasterKey(); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) {
		t.Fatalf("重新 EnsureMasterKey 后 key 未变化")
	}
}
