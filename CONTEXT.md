# 领域词表

本文件是 Little Timer 项目的领域词汇表。代码、注释、ADR、PR、issue 在指代这些概念时，使用本表里的术语，不要另造同义词或缩写。

## 受限上下文

- **Task** — 待办任务，自引用树（`parent_id` 指向父任务）。状态为 `inbox` / `active` / `done` / `archived`，带排期（`scheduled_start` / `scheduled_end`）、截止日、估时、手动评分与 `blocked_by` 依赖。子任务不允许设置重复规则。

- **Project** — 任务归属的项目，名称唯一，带颜色与排序；归档后默认列表不返回。任务可选关联一个 Project。

- **Tag** — 任务标签，名称唯一（大小写不敏感），与任务多对多。任务通过标签名引用，导入时自动创建缺失标签。

- **BlockedBy** — 任务依赖列表。被依赖任务未完成时完成操作返回 409 `task_blocked`；`force:true` 可跳过校验。禁止自依赖与成环。

- **Recurrence** — 重复规则（RRULE 子集：DAILY / WEEKLY BYDAY / MONTHLY，支持 COUNT / UNTIL）。任务完成后生成下一实例并写入 `next_task_id`，同一系列共享 `recurrence_series_id`；排期随规则平移。

- **Habit** — 可重复计时的主体，归属于一个 **HabitSet**。Habit 累积 **Session**（按日期汇总的时长），并带一个 `GoalSeconds`（每日目标）。统计与进度按配置时区的当天计算。

- **FocusSession** — 专注计时会话（`TimerSession`）。可关联 `task_id` 或 `habit_id`；完成后按任务 / 项目 / 天聚合进统计（`/api/stats/focus?group_by=task|project|day`）。

- **Import / Export** — 任务导入导出：Markdown 清单与 JSON 往返。导入只新增不覆盖，自动创建缺失的项目/标签，任务 `source=import`；导出 JSON 忽略 `blocked_by`（跨库 id 无意义）。

- **Keystore** — 主密钥托管后端：`auto`（跟随平台）、`secret-service`（系统密钥服务）、`file`（权限 0600 的密钥文件，供无头服务器 `--keystore file --key-file ...` 使用）。`auto` 不做静默降级，不可用即启动失败。

- **Vault** — 凭据 + 备份域。掌管内存加密的 `SecretStorage` blob、解锁状态、以及 `BackupManager` 的生命周期。备份的所有变更都过 `vault.Operations` 这一道闸门。Vault 关闭时返回一个带 `{Code, Message, Mode}` 的类型化 `*vault.Error`，适配器把它映射成前端"弹出主密码 modal"动作。

- **Backup** — SQLite 数据库的快照，写到配置的目标（`local` / `webdav` / `s3`）。云端目标的 backup 始终受 Vault 解锁状态约束。

- **Scheduler** — 纯函数式规则引擎，把 Task 按 Habit slot、四维手动 Score 和固定工作窗口摆到一天的时间槽里。无 DB、无 IO、可重现。契约：Scheduler 只摆位，不做自动打分；评分由用户或外部 Agent 写入。

- **Settings** — 持久化配置（`auth`、主题、备份目标、时区等）。掌管 JSON 序列化格式与磁盘读写。被 Clock、Vault 订阅。

- **MCP** — Model Context Protocol 接入层。服务端在 `/mcp` 暴露 Streamable HTTP 端点，与 `/api` 共用 Bearer token 鉴权；`little-timer mcp` 子命令提供 stdio 转发，只把请求转发到服务端 `/mcp`，不直接访问数据库。

## 横向术语

- **Operation** — 深化模块的 transport-neutral 用例方法（如 `habits.Operations.CreateHabit`）。Adapter 只做 transport 绑定到 operation；operation 拥有不变量。

- **Adapter** — transport 特定的实现，把 transport（HTTP JSON / Wails 反射）和 operation 模块互相转换。Adapter 唯一的逻辑是绑定和错误映射；不允许包含业务规则。

- **Seam** — 模块接口靠注入依赖把实现藏住的地方。Seam 在两个或更多 adapter 需要它时是"真的"（值得为之设计）；单个 adapter 是"假想 seam"，可以先内联。

- **Optimistic lock** — 客户端发它最后见到的 `version`，server 写成功后 bump `version`。冲突（`version` 过期）→ HTTP 409 + `code: "version_conflict"`。由 `middleware.ConflictGuard` 和 storage 的 `updateWithVersion` 系列强制。

- **Compile-time clock** — 注入模块的 `time.Time` 函数（替代模块里直接调 `time.Now`）。测试可钉死假时钟，不重写模块。
