/**
 * @description 定时器当前运行状态
 */
export interface TimerState {
  /** 当前计时值（秒） */
  time: number;
  /** 已经过的时间（秒） */
  elapsed?: number;
  /** 计时模式 */
  mode: "countdown" | "stopwatch";
  /** 是否正在运行 */
  is_running: boolean;
  /** 是否已结束 */
  is_finished: boolean;
  /** 是否处于休息阶段 */
  in_rest: boolean;
  /** 剩余循环次数 */
  loop_remaining: number;
  /** 循环总次数 */
  loop_total: number;
  /** 剩余休息时间（秒） */
  rest_remaining: number;
  /** 时区偏移量 */
  timezone: number;
  /** 关联的习惯 ID */
  habit_id?: number;
  /** 是否暂停（未开始时也为 true） */
  is_paused?: boolean;
  /** 是否有已开始过的会话 */
  started?: boolean;
  /** 倒计时工作阶段时长（秒） */
  work_duration?: number;
  /** 循环休息时长（秒） */
  rest_duration?: number;
  /** 循环次数，0 = 不限 */
  loop_count?: number;
}

/**
 * @description 应用基础设置
 */
export interface BasicSettings {
  /** 时区偏移量 */
  timezone: number;
  /** 界面语言 */
  language: string;
  /** 默认计时模式 */
  default_mode: string;
  /** 主题模式 */
  theme_mode: string;
  /** 壁纸路径或地址 */
  wallpaper?: string;
  /** 是否启用声音 */
  sound_enabled?: boolean;
  /** 是否启用滴答声 */
  sound_tick?: boolean;
  /** 是否启用结束提示音 */
  sound_finish?: boolean;
  /** 声音音量 */
  sound_volume?: number;
}

/**
 * @description 倒计时默认设置
 */
export interface CountdownDefaults {
  /** 默认持续时间（秒） */
  duration_seconds: number;
  /** 是否循环计时 */
  loop: boolean;
  /** 默认循环次数 */
  loop_count: number;
  /** 循环间隔时间（秒） */
  loop_interval_seconds: number;
}

/**
 * @description 正计时默认设置
 */
export interface StopwatchDefaults {
  /** 最大计时时间（秒） */
  max_seconds: number;
}

/**
 * @description `clock_defaults` 块：倒计时 / 正计时默认值。
 *
 * 与后端 `domain.ClockTaskConfig` 对齐（http settings handler 原样返回）。
 */
export interface ClockTaskConfig {
  /** 倒计时默认设置 */
  countdown: CountdownDefaults;
  /** 正计时默认设置 */
  stopwatch: StopwatchDefaults;
}

/**
 * @description 应用完整设置
 */
export interface Settings {
  /** 基础设置 */
  basic: BasicSettings;
  /** 时钟默认值（倒计时 / 正计时），GET /api/settings 必定返回 */
  clock_defaults?: ClockTaskConfig;
  /** 倒计时设置（历史平铺写法，保留兼容） */
  countdown?: CountdownDefaults;
  /** 正计时设置（历史平铺写法，保留兼容） */
  stopwatch?: StopwatchDefaults;
}

/**
 * @description 习惯集合信息
 */
export interface HabitSet {
  /** 集合 ID */
  id: number;
  /** 集合名称 */
  name: string;
  /** 集合描述 */
  description: string;
  /** 集合颜色 */
  color: string;
  /** 壁纸路径或地址 */
  wallpaper?: string;
  /** 创建时间 */
  created_at?: string;
}

/**
 * @description 习惯信息
 */
export interface Habit {
  /** 习惯 ID */
  id: number;
  /** 所属集合 ID */
  set_id: number;
  /** 习惯名称 */
  name: string;
  /** 目标时长（秒） */
  goal_seconds: number;
  /** 习惯颜色 */
  color: string;
  /** 壁纸路径或地址 */
  wallpaper?: string;
  /** 创建时间 */
  created_at?: string;
}

/**
 * @description 一次习惯计时会话
 */
export interface Session {
  /** 会话 ID */
  id: number;
  /** 关联的习惯 ID */
  habit_id: number;
  /** 会话持续时间（秒） */
  duration_seconds: number;
  /** 完成次数 */
  count: number;
  /** 开始时间 */
  started_at: string;
  /** 会话日期 */
  date: string;
}

/**
 * @description 习惯详情及进度信息
 */
export interface HabitDetail {
  /** 习惯 ID */
  id: number;
  /** 习惯名称 */
  name: string;
  /** 目标时长（秒） */
  goal_seconds: number;
  /** 习惯颜色 */
  color: string;
  /** 今日累计时长（秒） */
  today_seconds: number;
  /** 当前进度百分比 */
  progress_percent: number;
}

/**
 * @description 定时器实时进度
 */
export interface TimerProgress {
  /** 当前会话 ID */
  session_id: number | null;
  /** 当前习惯 ID */
  habit_id: number | null;
  /** 计时模式 */
  mode: string;
  /** 是否正在运行 */
  is_running: boolean;
  /** 是否已暂停 */
  is_paused: boolean;
  /** 是否已结束 */
  is_finished: boolean;
  /** 已经过的时间（秒） */
  elapsed_seconds: number;
  /** 剩余时间（秒） */
  remaining_seconds: number;
  /** 是否处于休息阶段 */
  in_rest: boolean;
}

/**
 * @description 开始计时结果
 */
export interface TimerStartResult {
  /** 关联的习惯 ID */
  habit_id: number | null;
  /** 创建的会话 ID */
  session_id?: number;
}

/**
 * @description 完成计时结果
 */
export interface TimerFinishResult {
  /** 操作状态 */
  status: string;
  /** 已经过的时间（秒） */
  elapsed_seconds: number;
  /** 关联的会话 ID */
  session_id?: number;
}

/**
 * @description 休息阶段结果
 */
export interface RestResult {
  /** 休息时长（秒） */
  rest_seconds: number;
}

/**
 * @description 恢复计时结果
 */
export interface ResumeResult {
  /** 关联的习惯 ID */
  habit_id: number | null;
}

/**
 * @description 创建会话结果
 */
export interface CreateSessionResult {
  /** 创建的会话 ID */
  id?: number;
  /** 关联的习惯 ID */
  habit_id: number;
  /** 会话持续时间（秒） */
  duration_seconds: number;
  /** 完成次数 */
  count: number;
  /** 会话日期 */
  date: string;
}

/**
 * @description 数据备份配置
 */
export interface BackupConfig {
  /** 是否启用备份 */
  enabled: boolean;
  /** 备份目标类型 */
  target_type: "local" | "webdav" | "s3";
  /** 本地备份路径 */
  local_path?: string;
  /** WebDAV 地址 */
  webdav_url?: string;
  /** WebDAV 用户名 */
  webdav_username?: string;
  /** WebDAV 密码 */
  webdav_password?: string;
  webdav_path_prefix?: string;
  /** S3 服务端点 */
  s3_endpoint?: string;
  /** S3 存储桶名称 */
  s3_bucket?: string;
  /** S3 区域 */
  s3_region?: string;
  /** S3 访问密钥 */
  s3_access_key?: string;
  /** S3 私密密钥 */
  s3_secret_key?: string;
  /** S3 路径前缀 */
  s3_path_prefix?: string;
  /** 自动备份间隔（小时） */
  auto_interval_hours?: number;
  /** 最大备份数量 */
  max_backups?: number;
}

/**
 * @description 备份列表项
 */
export interface BackupListItem {
  /** 备份名称 */
  name: string;
  /** 备份时间戳 */
  timestamp: number;
  /** 备份大小（字节） */
  size_bytes: number;
}

/**
 * @description 备份列表结果
 */
export interface BackupListResult {
  /** 请求是否成功 */
  success: boolean;
  /** 备份列表 */
  backups: BackupListItem[];
  /** 错误信息 */
  error?: string;
}

/**
 * @description 创建备份结果
 */
export interface BackupCreateResult {
  /** 请求是否成功 */
  success: boolean;
  /** 备份文件路径 */
  backup_path?: string;
  /** 备份写入目录（local target 的解析后绝对路径） */
  backup_dir?: string;
  /** 备份文件的完整路径（local target） */
  backup_location?: string;
  /** 错误信息 */
  error?: string;
}

/**
 * @description 恢复备份结果
 */
export interface BackupRestoreResult {
  /** 请求是否成功 */
  success: boolean;
  /** 错误信息 */
  error?: string;
}

/**
 * @description 校验备份结果
 */
export interface BackupVerifyResult {
  /** 请求是否成功 */
  success: boolean;
  /** 错误信息 */
  error?: string;
}

/**
 * @description 壁纸上传结果
 */
export interface WallpaperUploadResult {
  /** 上传后的文件名 */
  filename: string;
}

/**
 * @description 壁纸列表结果
 */
export interface WallpaperListResult {
  /** 壁纸名称 */
  name: string;
  /** 文件大小（字节） */
  size: number;
  /** 被 habits / habit_sets / settings 引用的次数 */
  refs: number;
}

/**
 * @description 壁纸删除结果
 */
export interface WallpaperDeleteResult {
  /** 删除是否成功 */
  success: boolean;
}

/**
 * @description 开始计时选项
 */
export interface TimerStartOptions {
  /** 计时模式 */
  mode?: "countdown" | "stopwatch";
  /** 工作时长（秒） */
  workDuration?: number;
  /** 休息时长（秒） */
  restDuration?: number;
  /** 循环次数 */
  loopCount?: number;
  /** 关联的待办任务 ID（透传为请求体的 task_id） */
  taskId?: number;
}

/**
 * 凭据子系统状态，与后端 `domain.CredentialStatus` 对齐。
 *
 * 取代 v1 的主口令状态对象（has_password / unlocked / locked_until /
 * unlock_time）—— 凭据改由操作系统原生密钥服务托管，不再有"设/解锁/锁定"
 * 这组状态。
 */
export interface CredentialStatus {
  /**
   * 后端标识：`secret-service` | `android-keystore` | `other` | `unavailable`。
   *
   * `unavailable` 表示**磁盘上有凭据文件但系统密钥环解不开**（keyring 被重置、
   * 条目被用户删除）。这不是"没有凭据"——此时应展示 `detail` 里的可操作原因，
   * 引导用户去修密钥服务；引导其重新填写凭据是错的，填了也解不开。
   */
  backend: string;
  /**
   * 仅当 backend === "unavailable" 时有值，决定展示哪组可操作文案：
   *
   * - `"format"`：磁盘上的凭据文件不是当前格式（v1 遗留文件、或未加密的垃圾）。
   *   密钥服务本身是好的，**唯一出路是重置凭据**；此时提示"去修密钥服务"是误诊。
   * - `"keystore"`：密钥服务坏了（master key 缺失、解封失败、平台无 keystore）。
   *   引导用户修密钥服务；引导其重新填写凭据是错的，填了也解不开。
   * - `""`：未提供（旧后端 / 正常态），按 `"keystore"` 文案兜底。
   */
  reason?: string;
  /** 仅当 backend === "unavailable" 时非空：可操作的失败原因。 */
  detail: string;
  /** secret store 内是否已有凭据。 */
  has_secret: boolean;
  /**
   * 系统密钥环（Linux 上为 XDG Secret Service / KWallet）当前是否处于锁定状态。
   *
   * 为 true 时加密凭据读不出来，云同步（WebDAV / S3 备份）不可用，
   * 此时 `reason` 为 `"locked"`。调用 `POST /api/credentials/unlock` 可触发
   * 桌面原生解锁对话框，成功后该字段回到 false。
   */
  locked?: boolean;
}

/**
 * @description GET /api/version 的返回：进程级构建信息。
 * UI 的版本号只允许来自这里，组件里不得写死。
 */
export interface AppVersionInfo {
  /** 发布版本（已去掉 tag 的 v 前缀）；无 ldflags 的构建为 "dev"。 */
  version: string;
  /** 构建时的短 commit hash；非 git 环境为 "unknown"。 */
  git_commit: string;
  /** 二进制加载时捕获的 RFC3339 时间。 */
  build_time: string;
}
