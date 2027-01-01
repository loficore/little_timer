# Windows 实机验收清单（DPAPI 凭据后端）

面向用户的 Windows 实机验收。逐项勾选；任何一项不符即为验收失败，附现象回报。

发布构建的可执行文件名是 `LittleTimer.exe`（不再是 `server.exe`），由
`little-timer-<版本>-windows-x86_64-setup.exe` 安装到
`%LOCALAPPDATA%\Programs\LittleTimer\`。

前置：Windows 10/11 桌面版，本地标准账户登录，使用上述安装器装好的 `LittleTimer.exe`
（或 `go build` 产物）。凭据文件为**主数据库同目录**下的 `secret.db`。

## 1. 登录即用（UX 红线）

- [ ] 首启 → 设置 → 备份页填写 WebDAV / S3 备份凭据 → 保存成功。
- [ ] **重启整个机器** → 解锁登录 → 直接启动应用并进入设置 → 备份页，
      **无需任何口令、授权或弹窗**即可使用（凭据状态区显示已保存）。
- [ ] 运行中强杀 `LittleTimer.exe` 进程 → 重新启动 → 已保存的备份凭据仍可用
      （备份配置里凭据字段为已填写状态），全程零输入。

## 2. 凭据后端展示

- [ ] 设置页凭据状态区显示后端为「**Windows 账户级凭据保护**」；
      `GET /api/credentials/status` 返回 `backend == "windows-dpapi"`。

## 3. 跨账户拷贝 → 拒绝解密 → 重置恢复（不锁死）

DPAPI blob 绑定当前 Windows 账户，跨账户/跨机不可解——这是特性不是缺陷。
验收其恢复路径：

- [ ] 在账户 A 下配好凭据、确认状态可用后登出；新建并登录第二个本地标准账户 B。
- [ ] 把 A 的 `secret.db` 拷入 B 使用的程序数据目录（与 B 的主数据库同目录），
      启动应用：凭据状态接口/设置页报 **unavailable（凭据不可用）**，
      应用其余功能不崩溃，B 侧任何操作都拿不到 A 的凭据明文。
- [ ] 在设置中点击「重置凭据」→ 返回成功（HTTP **204**），页面提示凭据已重置。
- [ ] 重新配置备份凭据（WebDAV 密码 / S3 密钥）→ 状态恢复 `windows-dpapi` 可用。
- [ ] 全过程**不出现 500 锁死**（重置按钮不可点、状态接口持续 5xx 均算失败）。

## 4. 篡改防护口径（如实，不夸大）

- [ ] 用十六进制编辑器直接改动 `secret.db` 中密文区（blob 末段，含 HMAC 的
      最后 16 字节）任意一字节 → 重启应用即拒绝读取该 blob，状态报
      unavailable；改回原字节则恢复正常。
- [ ] 对 blob 其余部位（头部元数据区）的单字节翻转：应用要么报错拒读，
      要么解出与原明文**逐字节相同**的结果。
      即真实不变量是——**凭据明文内容不可能被静默改写**；
      不承诺「任意 1 字节篡改必然拒绝」。

## 5. 上古安装（v1 遗留数据）提示口径

- [ ] 磁盘上只有 v1 时代遗留的 `secret.db`（文件头魔数为 `LTMSECv1`）：
      启动日志给出且仅给一行提示
      「检测到不再支持的 v1 凭据文件,请在设置中重置凭据」；
      应用不退出、不自动删文件，用户在设置中重置后恢复正常。
- [ ] 磁盘上**没有** v1 `secret.db`、只有 settings 表中的旧密文列
      （`backup_config` 的 `*_encrypted` 列）：启动**无任何提示**，
      这是预期行为。如实认知边界：旧列数据已无读取方，执行过一次
      「重置凭据」后即不可达，无法再找回其中内容。

## 6. 平台范围说明

- [ ] 本期范围：**Windows 为新增支持**；macOS 暂不在发布目标内
      （Keychain 后端另开 issue，见后续计划）；Linux / Android 行为不变
      （Secret Service / Android Keystore 各自路径无任何改动）。

## 7. 安装器 / WebView2 运行时（变更后必验）

安装器**按用户安装、免 UAC**，缺失 WebView2 运行时会静默补装。这一节覆盖
CI 覆盖不到的分支（CI runner 自带 WebView2，且不会真的验证「已装 runtime 不重装」）。

- [ ] **无 WebView2 的机器**（Win10 精简版 / 未装 Edge / 已卸载 WebView2 运行时）：
      静默或交互安装都能跑完，安装日志里出现「未检测到 WebView2 运行时，正在静默安装...」，
      装完 `LittleTimer.exe` 能起窗（不需要手动补运行时）。
- [ ] **已装 WebView2 的机器**（主流 Win10/11，或先装一次上一个用例的产物）：
      再装一次，安装日志里**不应**出现上面那行；若出现，说明运行时探测漏了
      `HKCU`（每用户）位置 —— 未提权的 bootstrapper 装的是每用户运行时。
- [ ] 卸载：开始菜单「Little Timer」项消失、桌面快捷方式消失（若曾勾选）、
      「应用和功能」里的条目消失，**且 `%AppData%\LittleTimer` 仍在**
      （主库与 `secret.db` 属于用户数据，卸载不得删）。
- [ ] 首次双击未签名的 `little-timer-<版本>-windows-x86_64-setup.exe` 会触发
      SmartScreen 警告，这是预期（本期不签名，见 spec §6）；「更多信息 → 仍要运行」
      后应能正常安装。

## 8. 存储层 DSN（`file:` URI + WAL）—— 2026-12 DSN 改造后必验

存储层现在用 `file:<path>?_foreign_keys=on&_journal_mode=WAL&_busy_timeout=5000`
打开数据库（`neo-src/internal/storage/sqlite.go`）。CI 的 Windows 任务只跑
`./internal/keystore/`，且 backend 的 Windows 门禁是 `CGO_ENABLED=0`（不编 sqlite
驱动），所以**这条路径在 Windows 上零自动化覆盖**，只能靠本节手工验：

- [ ] 全新安装首次启动：能建库并迁移到当前 schema（任务列表、统计页可用），
      日志里没有 `storage.open` 失败或 `unable to open database file`。
- [ ] 正常退出后，程序数据目录下出现 `little_timer.db-wal` / `-shm`
      （WAL 生效）；再启动能正常读到退出前的数据。
- [ ] 备份 → 改一条任务 → 还原：数据回到备份点，`integrity_check` 无报错，
      且还原后**不残留旧的 `-wal`/`-shm`**（还原逻辑在 rename 前删除 sidecar）。
- [ ] 还原失败路径：让备份文件不可读后再点还原，应用应给出错误、原库仍能打开；
      界面提示需要重启应用后才继续使用。
- [ ] 路径含中文或空格的用户目录（如 `C:\Users\张三\AppData\...`）也能正常打开
      （DSN 是 URI，`%HH` 解码之外的字符必须原样可用）。
