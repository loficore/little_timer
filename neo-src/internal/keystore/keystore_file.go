// keystore_file.go —— 文件 keystore 后端:master key 以普通文件落在磁盘上,
// 供没有原生密钥托管的环境(无 D-Bus Secret Service / 无 DPAPI 的服务器)
// 使用。文件名后端标识为 "file"。
//
// 文件格式(JSON):
//
//	{"version":1,"key":"<base64 编码的 32 字节 master key>"}
//
// 安全约定:
//   - key 文件先写唯一命名的临时文件,回读校验通过后再 rename 落盘,
//     权限 0600;父目录缺失时以 0700 创建。
//   - 读取时校验:必须是普通文件(符号链接一律拒绝)、version == 1、
//     base64 解码后长度必须为 32 字节。
//   - 权限位(mode&0077 == 0)与属主校验只在 POSIX 平台生效:windows 的
//     FileInfo.Perm() 只反映只读属性、属主是 SID,两项在那边由 ACL 负责
//     (见 keystore_file_plat_windows.go)。
//   - 校验不过一律报错,绝不静默重建 key —— 重建会让既有密文永久解不开。
//   - 密文布局与其他后端一致:nonce(12)||ct||tag(16),AES-256-GCM。
//
// 本文件不带 build tag,跨平台可编译;平台差异由 keystore_file_plat_*.go
// 两个小文件用 build tag 表达。
//
// master key 仅在调用栈内存中短暂存在;本包无任何日志输出,key 不落日志。

package keystore

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"little-timer/internal/crypto"
)

const (
	// fileKeyVersion 是 master key 文件的格式版本;读到的版本不符即拒绝。
	fileKeyVersion = 1

	// fileKeyMode 是 master key 文件的权限位(仅属主可读写)。
	fileKeyMode os.FileMode = 0o600

	// fileKeyDirMode 是 master key 父目录的权限位(仅属主可进出)。
	fileKeyDirMode os.FileMode = 0o700
)

// fileKeystore 是文件后端的 Keystore 实现。除创建时的串行锁外不可变,
// 所有方法并发安全。
type fileKeystore struct {
	path string

	// mu 串行化同进程内的创建流程:两个 goroutine 同时首次 EnsureMasterKey
	// 时,只有一个真正落盘,另一个看到已存在的合法 key 后直接返回。
	// 临时文件名已唯一化(即便跨进程也不会互相删改),这把锁进一步保证
	// "同一个 key 只发布一次"。
	mu sync.Mutex
}

// NewFileKeystore 返回以 path 为 master key 文件路径的后端。
// path 指向的文件在首次 EnsureMasterKey 时创建。
func NewFileKeystore(path string) Keystore { return &fileKeystore{path: path} }

// Name 返回 "file",供 UI/日志区分后端。
func (f *fileKeystore) Name() string { return "file" }

// Available 校验本后端可用:master key 的父目录存在(或可创建)且可写;
// key 文件已存在时,必须通过全部校验(权限/属主/格式)。
// 只用于启动期诊断,不缓存结果。
func (f *fileKeystore) Available() error {
	if err := f.checkPath(); err != nil {
		return err
	}
	dir := filepath.Dir(f.path)
	di, err := os.Stat(dir)
	switch {
	case err == nil:
		if !di.IsDir() {
			return fileErrUnavailable("master key 目录不是目录: %s", dir)
		}
		if err := dirWritable(dir); err != nil {
			return fileErrUnavailable("master key 目录不可写: %s(%v)", dir, err)
		}
	case errors.Is(err, fs.ErrNotExist):
		// 目录还不存在:要求其上级目录可写,真正的创建发生在 EnsureMasterKey。
		parent := filepath.Dir(dir)
		if err := dirWritable(parent); err != nil {
			return fileErrUnavailable("master key 目录不存在且无法创建: %s(%v)", dir, err)
		}
	default:
		return fileErrUnavailable("无法访问 master key 目录: %s(%v)", dir, err)
	}

	// key 文件已存在时必须完整合法;不合法直接拒绝,绝不静默重建。
	if _, err := os.Lstat(f.path); err == nil {
		if _, err := f.masterKey(); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fileErrUnavailable("无法访问 master key 文件: %s(%v)", f.path, err)
	}
	return nil
}

// EnsureMasterKey 幂等建立 master key:已存在且合法则跳过;缺失时生成
// 32 字节随机 key 落盘。已存在但不合法(权限过宽/属主不对/格式不符)时
// 直接报错,不覆盖既有文件。
func (f *fileKeystore) EnsureMasterKey() error {
	// 同进程内串行化:并发首次创建时只有一个走创建流程,其余看到已存在的
	// 合法 key 后 no-op,不会互相覆盖。
	f.mu.Lock()
	defer f.mu.Unlock()

	_, err := f.masterKey()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNotFound):
		return f.createMasterKey()
	default:
		return err
	}
}

// HasMasterKey 报告 master key 文件是否存在且可解析。
// 文件不存在返回 (false, nil);存在但不合规返回 (false, err)。
func (f *fileKeystore) HasMasterKey() (bool, error) {
	if _, err := f.masterKey(); err != nil {
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Seal 用 master key 加密明文,返回 nonce(12)||ct||tag(16)。
// key 文件缺失返回 ErrNotFound;key 文件不合规返回相应错误。
func (f *fileKeystore) Seal(plaintext []byte) ([]byte, error) {
	key, err := f.masterKey()
	if err != nil {
		return nil, err
	}
	return sealBlob(plaintext, key)
}

// Unseal 解密 Seal 的产物;认证失败返回 ErrUnseal。
// key 文件缺失返回 ErrNotFound。
func (f *fileKeystore) Unseal(blob []byte) ([]byte, error) {
	key, err := f.masterKey()
	if err != nil {
		return nil, err
	}
	return unsealBlob(blob, key)
}

// DeleteMasterKey 删除 master key 文件;不存在时幂等返回 nil。
func (f *fileKeystore) DeleteMasterKey() error {
	if err := f.checkPath(); err != nil {
		return err
	}
	if err := os.Remove(f.path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fileErrUnavailable("删除 master key 文件失败: %s(%v)", f.path, err)
	}
	return nil
}

// Locked 恒 (false, nil):文件后端的 master key 就是磁盘上的 0600 文件,
// 没有"锁定"这个概念。
func (f *fileKeystore) Locked() (bool, error) { return false, nil }

// Unlock 为 no-op:文件后端没有锁可解。
func (f *fileKeystore) Unlock() error { return nil }

// masterKey 读取并校验 master key 文件,返回 32 字节密钥。
// 文件不存在返回 ErrNotFound。
func (f *fileKeystore) masterKey() ([]byte, error) {
	if err := f.checkPath(); err != nil {
		return nil, err
	}
	data, err := f.readKeyFile()
	if err != nil {
		return nil, err
	}
	return decodeKeyFile(data)
}

// checkPath 拒绝空路径:没有落盘位置谈不上密钥托管。
func (f *fileKeystore) checkPath() error {
	if strings.TrimSpace(f.path) == "" {
		return fileErrUnavailable("master key 文件路径为空")
	}
	return nil
}

// readKeyFile 打开 master key 文件并校验其属性,返回文件原始字节。
//
// 先用 Lstat 看路径本身:符号链接一律拒绝(不跟随),避免 key 被引到别处;
// 再打开文件,用已打开 fd 的属性做权限/属主校验,确保"校验的文件"与
// "真正读到的文件"是同一个。父目录为 0700,同机其他用户无法置换。
func (f *fileKeystore) readKeyFile() ([]byte, error) {
	linfo, err := os.Lstat(f.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fileErrUnavailable("无法访问 master key 文件: %s(%v)", f.path, err)
	}
	if linfo.Mode()&fs.ModeSymlink != 0 {
		return nil, fileErrUnavailable("master key 文件是符号链接,拒绝使用: %s", f.path)
	}

	fh, err := os.Open(f.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fileErrUnavailable("打开 master key 文件失败: %s(%v)", f.path, err)
	}
	defer fh.Close()

	info, err := fh.Stat()
	if err != nil {
		return nil, fileErrUnavailable("读取 master key 文件属性失败: %s(%v)", f.path, err)
	}
	if err := checkKeyFile(info); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(fh)
	if err != nil {
		return nil, fileErrUnavailable("读取 master key 文件失败: %s(%v)", f.path, err)
	}
	return data, nil
}

// createMasterKey 生成 32 字节随机 key,经唯一临时文件 + rename 落盘。
//
// 临时文件名由 os.CreateTemp 随机生成(与正式文件同目录 → 同文件系统,
// rename 为原子替换):并发创建时各自的临时文件互不相干,不会出现
// "A 删掉 B 的临时文件、A 把 B 写了一半的文件改名成正式 key" 的窗口。
// rename 前会回读临时文件做一次完整解析校验,确保发布的永远是完整合法
// 的 key 文件 —— 损坏的 key 无法自动重建,发布半成品等于永久锁死。
func (f *fileKeystore) createMasterKey() error {
	if err := f.checkPath(); err != nil {
		return err
	}
	dir := filepath.Dir(f.path)
	if err := ensureKeyDir(dir); err != nil {
		return err
	}
	data, err := encodeKeyFile(crypto.GenerateKey())
	if err != nil {
		return fileErrUnavailable("序列化 master key 失败: %v", err)
	}
	// 写盘前先自校验序列化结果,避免把格式错误的内容写出去。
	if _, err := decodeKeyFile(data); err != nil {
		return fileErrUnavailable("生成的 master key 文件自校验失败: %v", err)
	}

	// 唯一临时名;不做预删 —— 预删会误删别的进程正在写的临时文件。
	fh, err := os.CreateTemp(dir, ".little-timer-keystore-*.tmp")
	if err != nil {
		return fileErrUnavailable("创建 master key 临时文件失败: %s(%v)", dir, err)
	}
	tmp := fh.Name()
	// CreateTemp 已用 0600 创建;umask 可能收掉属主位,显式 chmod 固定。
	if err := fh.Chmod(fileKeyMode); err != nil {
		fh.Close()
		os.Remove(tmp)
		return fileErrUnavailable("设置 master key 文件权限失败: %s(%v)", tmp, err)
	}
	if _, err := fh.Write(data); err != nil {
		fh.Close()
		os.Remove(tmp)
		return fileErrUnavailable("写入 master key 文件失败: %s(%v)", tmp, err)
	}
	if err := fh.Sync(); err != nil {
		fh.Close()
		os.Remove(tmp)
		return fileErrUnavailable("同步 master key 文件失败: %s(%v)", tmp, err)
	}
	if err := fh.Close(); err != nil {
		os.Remove(tmp)
		return fileErrUnavailable("关闭 master key 文件失败: %s(%v)", tmp, err)
	}
	// 发布前回读校验:rename 只能保证原子替换,不能保证源文件已完整。
	if err := verifyKeyFileContent(tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	// 发布前再确认一次:若并发的另一个实例/进程已经发布了 key,就直接采用
	// 它,不要把自己的 key 盖上去 —— 盖上去会让对方已经加密的数据解不开。
	if _, err := os.Lstat(f.path); err == nil {
		os.Remove(tmp)
		if _, err := f.masterKey(); err != nil {
			return err
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		os.Remove(tmp)
		return fileErrUnavailable("无法访问 master key 文件: %s(%v)", f.path, err)
	}
	if err := os.Rename(tmp, f.path); err != nil {
		os.Remove(tmp)
		// 并发实例抢先发布了 key,或 Windows 上目标被短暂占用导致 rename
		// 失败(Go 的 os.Open 在 Windows 上不带 FILE_SHARE_DELETE,替换已打开
		// 的目标会报共享冲突):只要目标已存在且合法,就算成功 —— 与 POSIX
		// 上「rename 覆盖已存在目标」的效果一致。
		if _, statErr := os.Lstat(f.path); statErr == nil {
			if _, keyErr := f.masterKey(); keyErr == nil {
				return nil
			}
		}
		return fileErrUnavailable("落盘 master key 文件失败: %s(%v)", f.path, err)
	}
	return nil
}

// verifyKeyFileContent 回读文件并按 master key 文件格式校验,确认内容
// 完整合法后才允许发布为正式 key。
func verifyKeyFileContent(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fileErrUnavailable("回读 master key 临时文件失败: %s(%v)", path, err)
	}
	if _, err := decodeKeyFile(data); err != nil {
		return fileErrUnavailable("master key 临时文件内容校验失败: %s(%v)", path, err)
	}
	return nil
}

// keyFileDoc 是 master key 文件的 JSON 结构。
type keyFileDoc struct {
	Version int    `json:"version"`
	Key     string `json:"key"`
}

// encodeKeyFile 把 32 字节 master key 序列化为文件内容。
func encodeKeyFile(key []byte) ([]byte, error) {
	doc := keyFileDoc{
		Version: fileKeyVersion,
		Key:     base64.StdEncoding.EncodeToString(key),
	}
	return json.Marshal(doc)
}

// decodeKeyFile 解析并校验 master key 文件内容,返回 32 字节密钥。
// 格式不符既是"通道不可用"也是"密钥材料不可用",两种哨兵都包装,
// 调用方按任一哨兵匹配均可。
func decodeKeyFile(data []byte) ([]byte, error) {
	var doc keyFileDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fileErrKeyFormat("master key 文件不是合法 JSON: %v", err)
	}
	if doc.Version != fileKeyVersion {
		return nil, fileErrKeyFormat("master key 文件版本 = %d,期望 %d", doc.Version, fileKeyVersion)
	}
	key, err := base64.StdEncoding.DecodeString(doc.Key)
	if err != nil {
		return nil, fileErrKeyFormat("master key 不是合法 base64: %v", err)
	}
	if err := decodeMasterKey(key); err != nil {
		// decodeMasterKey 已包装 ErrUnseal,这里再补上 ErrUnavailable。
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return key, nil
}

// checkKeyFile 校验 master key 文件属性:必须是普通文件;在权限位语义成立
// 的平台(POSIX)再校验 mode&0077 == 0 与属主为当前用户。
//
// windows 上跳过权限位与属主校验:FileInfo.Perm() 只反映只读属性、属主是
// SID,两项判据都不成立(访问控制由 ACL 负责)。取不到当前用户 uid 的
// 环境同样跳过属主校验,但权限位校验始终生效。
func checkKeyFile(info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return fileErrUnavailable("master key 必须是普通文件")
	}
	if filePermSemanticsSupported() {
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			return fileErrUnavailable("master key 文件权限过宽(%#o),应收紧为 0600", perm)
		}
	}
	if fileOwnerSemanticsSupported() {
		if uid, ok := fileOwnerUID(info); ok {
			if cur, ok := currentUID(); ok && uid != cur {
				return fileErrUnavailable("master key 文件属主不是当前用户")
			}
		}
	}
	return nil
}

// ensureKeyDir 确保 master key 的父目录存在;缺失时以 0700 创建
// (只收紧新建目录,不改动已存在目录的权限)。
func ensureKeyDir(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fileErrUnavailable("无法访问 master key 目录: %s(%v)", dir, err)
	}
	if err := os.MkdirAll(dir, fileKeyDirMode); err != nil {
		return fileErrUnavailable("创建 master key 目录失败: %s(%v)", dir, err)
	}
	// umask 可能收掉新建目录的权限位,显式 chmod 固定为 0700。
	if err := os.Chmod(dir, fileKeyDirMode); err != nil {
		return fileErrUnavailable("设置 master key 目录权限失败: %s(%v)", dir, err)
	}
	return nil
}

// dirWritable 报告目录是否可写:实际建一个临时文件再删掉,比看 mode 位
// 准确(root 身份下 mode 位可能只读但仍可写)。
func dirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".little-timer-keystore-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

// fileErrUnavailable 构造包装 ErrUnavailable 的错误。
func fileErrUnavailable(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnavailable, fmt.Sprintf(format, args...))
}

// fileErrKeyFormat 构造 master key 文件格式不合规的错误:同时包装
// ErrUnavailable 与 ErrUnseal —— 通道不可用、密钥材料也不可用。
func fileErrKeyFormat(format string, args ...any) error {
	return fmt.Errorf("%w: %s: %w", ErrUnavailable, fmt.Sprintf(format, args...), ErrUnseal)
}

// currentUID 返回当前进程的 uid,取自 passwd 数据库。取不到时返回
// ok=false(属主校验随之跳过)。结果缓存,避免每次读 key 都查一次 NSS。
var currentUID = sync.OnceValues(func() (uint32, bool) {
	u, err := user.Current()
	if err != nil {
		return 0, false
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		// 非数字 uid(例如 windows 的 SID):本平台不做属主校验。
		return 0, false
	}
	return uint32(uid), true
})

// fileOwnerUID 取出文件的属主 uid。unix 平台的 FileInfo.Sys() 是
// *syscall.Stat_t(含 Uid 字段);其它平台没有该字段,返回 ok=false。
// 这里用反射而不是拆 build tag,是为了让本后端保持单文件、跨平台可编译;
// unix 上取到的就是内核上报的 uid,语义与 syscall.Stat_t.Uid 一致。
func fileOwnerUID(info os.FileInfo) (uint32, bool) {
	v := reflect.ValueOf(info.Sys())
	for v.IsValid() && v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return 0, false
		}
		v = v.Elem()
	}
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return 0, false
	}
	f := v.FieldByName("Uid")
	switch f.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return uint32(f.Uint()), true
	}
	return 0, false
}
