//go:build !windows

// keystore_file_plat_unix.go —— 文件后端在 POSIX 平台上的权限语义。
//
// unix 上 os.FileInfo.Mode().Perm() 反映真实的 rwx 位,mode&0077 == 0
// 是"仅属主可读写"的有效判据;文件属主取自内核上报的 uid,当前用户 uid
// 取自 passwd 数据库,两者可比 —— 因此权限位与属主两项校验都生效。

package keystore

// filePermSemanticsSupported 报告该平台的权限位是否可信可判。
// unix:可信(真实 rwx 位)。
func filePermSemanticsSupported() bool { return true }

// fileOwnerSemanticsSupported 报告该平台是否能可靠比较文件属主。
// unix:可信(内核 uid vs passwd uid)。
func fileOwnerSemanticsSupported() bool { return true }
