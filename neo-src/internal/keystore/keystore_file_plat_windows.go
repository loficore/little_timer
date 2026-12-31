//go:build windows

// keystore_file_plat_windows.go —— 文件后端在 windows 上的权限语义。
//
// windows 上 os.FileInfo.Mode().Perm() 只反映"只读"属性(典型返回 0666
// 或 0444),不表达 POSIX 权限位 —— 即使用 Chmod(0600) 也只会把文件切成
// 可写,读回来仍是 0666。因此不能按 POSIX 的 mode&0077 == 0 判"权限过宽",
// 否则本后端自己刚创建的文件也会被判违规,导致 EnsureMasterKey 写入成功后
// HasMasterKey/Seal/Unseal 全部失败。
//
// windows 的访问控制由 ACL(DACL)承担,文件属主同样是 SID 而非数值 uid,
// 无法与 os/user 解析出的当前用户 uid 直接比较。两项校验在 windows 上
// 显式跳过,而不是依赖"SID 解析恰好失败"这种巧合。

package keystore

// filePermSemanticsSupported 报告该平台的权限位是否可信可判。
// windows:不可信(Perm() 只反映只读属性),跳过 POSIX 式权限位校验,
// 访问控制交给 ACL。
func filePermSemanticsSupported() bool { return false }

// fileOwnerSemanticsSupported 报告该平台是否能可靠比较文件属主。
// windows:不可信(SID vs 数值 uid),跳过属主校验。
func fileOwnerSemanticsSupported() bool { return false }
