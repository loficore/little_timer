import type {
    TimerState,
    Settings,
    TimerProgress,
    TimerStartOptions,
    TimerStartResult,
    TimerFinishResult,
    RestResult,
    ResumeResult,
    HabitSet,
    Habit,
    HabitDetail,
    Session,
    CreateSessionResult,
    BackupConfig,
    BackupListResult,
    BackupCreateResult,
    BackupRestoreResult,
    BackupVerifyResult,
    WallpaperUploadResult,
    WallpaperListResult,
    WallpaperDeleteResult,
  CredentialStatus,
  AppVersionInfo,
} from "../types/api";
import type {
    FocusStatsDTO,
    ImportResultDTO,
    ProjectDTO,
    TagDTO,
    TaskCreateInput,
    TaskDTO,
    TaskListFilter,
    TaskPatch,
    TaskStatsDTO,
    SubtaskDTO,
    SchedulerPlan,
    ScheduleApplyPlacement,
} from "../types/tasks";
import type { PlatformApi, TaskScoresPatch } from "./platformApi";

/**
 * API 客户端，用于与后端 API 进行交互
 */

/**
 * VersionConflictError —— PATCH/PUT/DELETE 返回 409 时抛出的 sentinel。
 *
 * 后端 ConflictGuard 在 storage 层 updateWithVersion 影响 0 行时统一返回
 * HTTP 409 + code=version_conflict,前端在拿到这个错误时应:
 *   1) 用 getTask(id) 拉最新版本与字段;
 *   2) 重新提交(有界重试 1 次),或把决策交回用户(展示冲突横幅)。
 *
 * 不复用普通 Error(仅 message 含 "409"),保证 instanceof 判定稳。
 */
export class VersionConflictError extends Error {
    /** 后端 409 响应里的稳定 code（version_conflict / task_blocked），无 body 时缺省。 */
    readonly code?: string;

    constructor(message = "version conflict", code?: string) {
        super(message);
        this.name = "VersionConflictError";
        this.code = code;
    }
}

/**
 * ApiError —— 非 2xx 且非 409 的响应错误，保留 HTTP status 与后端稳定 code，
 * 供上层把业务错误（如 tag_name_taken）翻成用户文案而非直接弹原始 HTTP 文本。
 */
export class ApiError extends Error {
    readonly status: number;
    readonly code?: string;

    /** @param message 错误信息 @param status HTTP 状态码 @param code 后端稳定错误 code */
    constructor(message: string, status: number, code?: string) {
        super(message);
        this.name = "ApiError";
        this.status = status;
        this.code = code;
    }
}

/**
 * responseError —— 非 2xx 响应的统一错误构造（唯一出口）。
 *
 * 409 一律映射为 VersionConflictError（保留后端 code 供上层区分
 * version_conflict / task_blocked / project_name_taken），其余映射为 ApiError
 * （同样保留 status 与 code）。fetchJson / request /
 * 其它 raw fetch 路径共用，避免各方法各自复制一遍 409 判断。
 */
async function responseError(res: Response): Promise<Error> {
    const body = await res.text();
    let code: string | undefined;
    try {
        const parsed: unknown = JSON.parse(body);
        if (
            parsed &&
            typeof parsed === "object" &&
            "code" in parsed &&
            typeof (parsed as { code?: unknown }).code === "string"
        ) {
            code = (parsed as { code: string }).code;
        }
    } catch {
        // body 可能为空或非 JSON，沿用默认错误信息
    }
    if (res.status === 409) {
        return new VersionConflictError("version conflict", code);
    }
    return new ApiError(`HTTP ${res.status}: ${body}`, res.status, code);
}

/**
 * TaskScoresPatch —— PATCH /api/tasks/:id/scores 的请求体形状（见
 * `platformApi.ts`，与 transport 契约同源，此处仅转出以保持既有导入路径）。
 */
export type { TaskScoresPatch };

export class APIClient implements PlatformApi {
    public baseUrl: string;
    private authToken: string | null = null;

    /**
     * ensureMutationVersion —— 给 POST/PATCH/PUT/DELETE 注入 ConflictGuard
     * 要求的 `If-Match: "<version>"` header。
     *
     * 设计:
     *  - GET/HEAD/OPTIONS 原样返回(读不需要乐观锁)。
     *  - 已显式设置 If-Match(如 task 真实 version / capture 的 "0")不覆盖。
     *  - 其余资源(backup/settings/timer/wallpaper/habit/...)缺省 `"0"`。
     *    中间件 Task 3 仅做存在性校验,正确性校验仅 tasks 行(Task 4),
     *    所以对无版本语义的资源送 "0" 即可满足 400 防呆。
     *
     * 集中放在 fetchJson 是为了**不漏** —— Critical finding 指出手动
     * 加头的方法在 review 时漏了 ~20 个,这里用唯一出口一次性覆盖。
     */
    private ensureMutationVersion(init?: RequestInit): RequestInit | undefined {
        if (!init) return init;
        const method = (init.method ?? "GET").toUpperCase();
        if (method === "GET" || method === "HEAD" || method === "OPTIONS") {
            return init;
        }
        const headers: Record<string, string> = {
            ...((init.headers ?? {}) as Record<string, string>),
        };
        if (!headers["If-Match"]) {
            headers["If-Match"] = '"0"';
        }
        return { ...init, headers };
    }

    /**
     * 内部辅助函数：统一处理 fetch 响应和 JSON 解析
     * @param url 请求 URL
     * @param options RequestInit 选项
     * @returns Promise<T> 解析后的 JSON 数据
     */
    private async fetchJson<T>(url: string, options?: RequestInit): Promise<T> {
        const res = await fetch(url, this.ensureMutationVersion(options));
        if (!res.ok) {
            throw await responseError(res);
        }
        // 204 No Content 没有 body：res.json() 会抛 "Unexpected end of JSON
        // input"（Firefox: "JSON.parse: unexpected end of data at line 1 column
        // 1 of the JSON data"），把一次**成功**的写操作报成失败。这里对无内容
        // 响应直接返回 undefined，由调用方按 void 消费。
        if (res.status === 204) {
            return undefined as T;
        }
        return res.json() as Promise<T>;
    }

    /**
     * 只关心状态码、不解析 body 的请求。
     *
     * reset 成功时返回 204 No Content，走 fetchJson 会在
     * res.json() 上抛"Unexpected end of JSON input"，把成功报成失败。
     */
    private async request(url: string, options?: RequestInit): Promise<void> {
        const res = await fetch(url, this.ensureMutationVersion(options));
        if (!res.ok) {
            throw await responseError(res);
        }
    }

    /**
     * 构造函数，接受 API 基础 URL
     * @param {string} baseUrl API 基础 URL，例如 http://localhost:8000
     */
    constructor(baseUrl: string) {
        this.baseUrl = baseUrl;
    }

    /**
     * 设置认证 Token（用于 Authorization header）
     * @param {string | null} token 认证 Token，设为 null 可清除
     */
    setAuthToken(token: string | null): void {
        this.authToken = token;
    }

    /**
     * 获取当前认证 Token
     * @returns {string | null} 当前 Token
     */
    getAuthToken(): string | null {
        return this.authToken;
    }

    /**
     * 获取当前计时器状态
     * @returns {Promise<TimerState>} 返回一个 Promise，解析为 TimerState 对象
     */
    async getState(): Promise<TimerState> {
        return this.fetchJson<TimerState>(`${this.baseUrl}/api/state`);
    }

    /**
     * 获取进程级构建信息（版本号 / commit / 构建时间）。
     *
     * UI 的版本号只允许来自这里；不要在组件里写死。
     */
    async getVersion(): Promise<AppVersionInfo> {
        return this.fetchJson<AppVersionInfo>(`${this.baseUrl}/api/version`);
    }

    /**
     * 开始计时器
     * @param {number} [habitId] 习惯 ID（可选）
     * @param {TimerStartOptions} [options] 计时配置（可选，含关联任务 taskId）
     * @returns {Promise<TimerStartResult>} 返回一个 Promise，表示操作完成
     */
    async startTimer(habitId?: number, options?: TimerStartOptions): Promise<TimerStartResult> {
        const body: Record<string, string | number | boolean> = {};
        if (habitId) body.habit_id = habitId;
        if (options) {
            if (options.mode) body.mode = options.mode;
            if (options.workDuration) body.work_duration = options.workDuration;
            if (options.restDuration) body.rest_duration = options.restDuration;
            if (options.loopCount) body.loop_count = options.loopCount;
            // 关联的待办任务（后端校验任务存在，不存在返回 400）。
            if (options.taskId) body.task_id = options.taskId;
        }
        return this.fetchJson<TimerStartResult>(`${this.baseUrl}/api/start`, {
            method: "POST",
            headers: Object.keys(body).length > 0 ? { "Content-Type": "application/json" } : {},
            body: Object.keys(body).length > 0 ? JSON.stringify(body) : undefined,
        });
    }

    /**
     * 结束计时器（停止并计入统计）
     * @returns {Promise<TimerFinishResult>} 累计时间
     */
    async finishTimer(): Promise<TimerFinishResult> {
        return this.fetchJson<TimerFinishResult>(`${this.baseUrl}/api/timer/finish`, { method: "POST" });
    }

    /**
     * 获取计时进度（用于刷新恢复）
     * @returns {Promise<TimerProgress>} 计时进度
     */
    async getTimerProgress(): Promise<TimerProgress> {
        return this.fetchJson<TimerProgress>(`${this.baseUrl}/api/timer/progress`);
    }

    /**
     * 恢复计时器（从暂停继续）
     * @param {number} [habitId] 习惯 ID（可选）
     */
    async resumeTimer(habitId?: number): Promise<ResumeResult> {
        return this.startTimer(habitId);
    }

    /**
     * 开始休息
     * @returns {Promise<RestResult>} 休息时长
     */
    async startRest(): Promise<RestResult> {
        return this.fetchJson<RestResult>(`${this.baseUrl}/api/timer/rest`, { method: "POST" });
    }

    /**
     * 暂停计时器
     * @returns {Promise<void>} 返回一个 Promise，表示操作完成
     */
    async pauseTimer(): Promise<void> {
        return this.fetchJson<void>(`${this.baseUrl}/api/pause`, { method: "POST" });
    }

    /**
     * 重置计时器
     */
    async resetTimer(): Promise<void> {
        return this.fetchJson<void>(`${this.baseUrl}/api/reset`, { method: "POST" });
    }

    /**
     * 切换计时器模式
     * @param {"countdown" | "stopwatch"} mode 目标模式
     */
    async changeMode(mode: "countdown" | "stopwatch"): Promise<void> {
        return this.fetchJson<void>(`${this.baseUrl}/api/mode`, {
            method: "POST",
            body: mode,
        });
    }

    /**
     * 获取设置
     * @returns {Promise<Settings>} 返回一个 Promise，解析为 Settings 对象
     */
    async getSettings(): Promise<Settings> {
        return this.fetchJson<Settings>(`${this.baseUrl}/api/settings`);
    }

    /**
     * 更新设置
     * @param {object} settings 要更新的设置对象
     * @returns {Promise<void>} 返回一个 Promise，表示操作完成
     */
    async updateSettings(settings: object): Promise<void> {
        return this.fetchJson<void>(`${this.baseUrl}/api/settings`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(settings),
        });
    }

    /**
     * 获取习惯集列表
     * @returns {Promise<HabitSet[]>} 返回一个 Promise，解析为习惯集列表
     */
    async getHabitSets(): Promise<HabitSet[]> {
        return this.fetchJson<HabitSet[]>(`${this.baseUrl}/api/habit-sets`);
    }

    /**
     * 创建习惯集
     * @param {string} name
     * @param {string} description
     * @param {string} color
     * @returns {Promise<HabitSet>} 返回一个 Promise，解析为创建的习惯集对象
     */
    async createHabitSet(name: string, description: string, color: string): Promise<HabitSet> {
        return this.fetchJson<HabitSet>(`${this.baseUrl}/api/habit-sets`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ name, description, color }),
        });
    }

    /**
     * 更新习惯集
     * @param {number} id 习惯集 ID
     * @param {string} name 名称
     * @param {string} description 描述
     * @param {string} color 颜色
     * @param {string} wallpaper 壁纸（可选）
     * @returns {Promise<HabitSet>}
     */
    async updateHabitSet(id: number, name: string, description: string, color: string, wallpaper?: string): Promise<HabitSet> {
        return this.fetchJson<HabitSet>(`${this.baseUrl}/api/habit-sets/${id}`, {
            method: "PUT",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ name, description, color, wallpaper: wallpaper || "" }),
        });
    }

    /**
     * 删除习惯集
     * @param {number} id 习惯集 ID
     * @returns {Promise<void>}
     */
    async deleteHabitSet(id: number): Promise<void> {
        return this.fetchJson<void>(`${this.baseUrl}/api/habit-sets/${id}`, {
            method: "DELETE",
        });
    }

    /**
     * 获取习惯列表
     * @returns {Promise<Habit[]>} 返回一个 Promise，解析为习惯列表
     */
    async getHabits(): Promise<Habit[]> {
        return this.fetchJson<Habit[]>(`${this.baseUrl}/api/habits`);
    }

    /**
     * 创建习惯
     * @param {number} setId 习惯集 ID
     * @param {string} name 习惯名称
     * @param {number} goalSeconds 目标时间（秒）
     * @param {string} color 颜色
     * @returns {Promise<Habit>}
     */
    async createHabit(setId: number, name: string, goalSeconds: number, color: string): Promise<Habit> {
        return this.fetchJson<Habit>(`${this.baseUrl}/api/habits`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
                set_id: setId,
                name,
                goal_seconds: goalSeconds,
                color,
            }),
        });
    }

    /**
     * 删除习惯
     * @param {number} id
     * @returns {Promise<void>} 返回一个 Promise
     */
    async deleteHabit(id: number): Promise<void> {
        return this.fetchJson<void>(`${this.baseUrl}/api/habits/${id}`, {
            method: "DELETE",
        });
    }

    /**
     * 更新习惯
     * @param {number} id 习惯 ID
     * @param {string} name 名称
     * @param {number} goalSeconds 目标时长（秒）
     * @param {string} color 颜色
     * @param {string} wallpaper 壁纸（可选）
     * @returns {Promise<Habit>}
     */
    async updateHabit(id: number, name: string, goalSeconds: number, color: string, wallpaper?: string): Promise<Habit> {
        return this.fetchJson<Habit>(`${this.baseUrl}/api/habits/${id}`, {
            method: "PUT",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
                name,
                goal_seconds: goalSeconds,
                color,
                wallpaper: wallpaper || "",
            }),
        });
    }

    /**
     * 创建记录
     * @param {number} habitId 习惯 ID
     * @param {number} durationSeconds 持续时间（秒）
     * @param {number} count 次数
     * @param {string} date 日期
     * @returns {Promise<CreateSessionResult>} 返回一个 Promise，解析为创建的记录对象
     */
    async createSession(habitId: number, durationSeconds: number, count: number, date: string): Promise<CreateSessionResult> {
        return this.fetchJson<CreateSessionResult>(`${this.baseUrl}/api/sessions`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
                habit_id: habitId,
                duration_seconds: durationSeconds,
                count,
                date,
            }),
        });
    }

    /**
     * 获取记录列表
     * @param {string} date 日期
     * @param {string} startDate 开始日期
     * @param {string} endDate 结束日期
     * @returns {Promise<Session[]>} 返回一个 Promise，解析为记录列表
     */
    async getSessions(date?: string, startDate?: string, endDate?: string): Promise<Session[]> {
        const params = new URLSearchParams();
        if (date) params.set("date", date);
        if (startDate) params.set("start_date", startDate);
        if (endDate) params.set("end_date", endDate);

        return this.fetchJson<Session[]>(`${this.baseUrl}/api/sessions?${params.toString()}`);
    }

    /**
     * 获取习惯详情
     * @param {number} habitId 习惯 ID
     * @param {string} [date] 日期（可选，默认今天）
     * @returns {Promise<HabitDetail>} 返回习惯详情对象
     */
    async getHabitDetail(habitId: number, date?: string): Promise<HabitDetail> {
        const params = new URLSearchParams();
        if (date) params.set("date", date);
        return this.fetchJson<HabitDetail>(`${this.baseUrl}/api/habits/${habitId}/detail?${params.toString()}`);
    }

    /**
     * 创建数据库备份
     * @returns 解析为结果对象的 Promise，含成功状态、backup_path 或错误信息
     */
    async createBackup(): Promise<BackupCreateResult> {
        return this.fetchJson<BackupCreateResult>(`${this.baseUrl}/api/backup/create`, { method: "POST" });
    }

    /**
     * 获取备份列表
     * @returns 解析为备份信息数组的 Promise
     */
    async listBackups(): Promise<BackupListResult> {
        return this.fetchJson<BackupListResult>(`${this.baseUrl}/api/backup/list`);
    }

    /**
     * 从备份恢复数据库
     * @param name - 要从中恢复的备份文件名
     * @returns 解析为成功状态或错误信息的 Promise
     */
    async restoreBackup(name: string): Promise<BackupRestoreResult> {
        return this.fetchJson<BackupRestoreResult>(`${this.baseUrl}/api/backup/restore`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ name }),
        });
    }

    /**
     * 删除指定备份
     * @param name - 要删除的备份文件名
     * @returns 解析为成功状态或错误信息的 Promise
     */
    async deleteBackup(name: string): Promise<BackupVerifyResult> {
        return this.fetchJson<BackupVerifyResult>(`${this.baseUrl}/api/backup/${encodeURIComponent(name)}`, {
            method: "DELETE",
        });
    }

    /**
     * 验证备份目标配置是否有效
     * @returns 解析为成功状态或错误信息的 Promise
     */
    async verifyBackup(): Promise<BackupVerifyResult> {
        return this.fetchJson<BackupVerifyResult>(`${this.baseUrl}/api/backup/verify`, { method: "POST" });
    }

    /**
     * 获取凭据子系统状态。
     *
     * backend 为 "unavailable" 表示磁盘上有凭据文件但系统密钥环解不开
     * （keyring 被重置 / 条目被删）。此时 Detail 给出原因，**不应**引导
     * 用户重新填写凭据——那是环境问题，填了也白填。
     */
    async getCredentialStatus(): Promise<CredentialStatus> {
        return this.fetchJson<CredentialStatus>(`${this.baseUrl}/api/credentials/status`);
    }

    /**
     * 重置凭据：删除系统密钥环中的主密钥并清空全部凭据。
     * 破坏性操作，用户需重新填写 API Key 与备份凭据。
     */
    async resetCredentials(): Promise<void> {
        await this.request(`${this.baseUrl}/api/credentials/reset`, { method: "POST" });
    }

    /**
     * 触发系统密钥环的原生解锁对话框（KWallet / gnome-keyring）。
     *
     * 后端 `POST /api/credentials/unlock` 走 XDG Secret Service 的 Prompt
     * 协议：集合被锁定时 daemon 交回一个 Prompt 对象，调用它就会让桌面弹出
     * 自己的解锁界面（KDE 上即 KWallet 的钱包解锁框）。成功返回最新凭据状态
     * （`locked=false`）；用户取消或仍锁定 → 409 `unlock_failed`。
     *
     * 只有需要交互解锁的后端（secret-service）会真的弹框；file / android /
     * windows 后端没有"锁"这个概念，直接返回当前状态。
     */
    async unlockCredentials(): Promise<CredentialStatus> {
        return this.fetchJson<CredentialStatus>(`${this.baseUrl}/api/credentials/unlock`, {
            method: "POST",
        });
    }

    /**
     * 获取当前备份配置
     * @returns 解析为 BackupConfig 对象的 Promise
     */
    async getBackupConfig(): Promise<BackupConfig> {
        return this.fetchJson<BackupConfig>(`${this.baseUrl}/api/backup/config`);
    }

    /**
     * 更新备份配置
     * @param config - 含更新后设置的 BackupConfig 对象
     * @returns 解析为成功状态或错误信息的 Promise
     */
    async updateBackupConfig(config: BackupConfig): Promise<{ success: boolean; error?: string }> {
        return this.fetchJson<{ success: boolean; error?: string }>(`${this.baseUrl}/api/backup/config`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(config),
        });
    }

    /**
     * 上传壁纸图片
     * @param {File} file 图片文件
     * @returns {Promise<WallpaperUploadResult>} 上传后的文件名
     */
    async uploadWallpaper(file: File): Promise<WallpaperUploadResult> {
        const formData = new FormData();
        formData.append("file", file);

        // v11:ConflictGuard 要求 mutation 带 If-Match。uploadWallpaper 用 raw
        // fetch(FormData 不能走 fetchJson 那条 Content-Type 自动注入路径),
        // 这里手动补 header。wallpaper 无版本语义,送 "0"。
        const response = await fetch(`${this.baseUrl}/api/wallpapers`, {
            method: "POST",
            headers: { "If-Match": '"0"' },
            body: formData,
        });
        if (!response.ok) {
            throw new Error(`Error uploading wallpaper: ${response.statusText}`);
        }
        return await response.json();
    }

    /**
     * 获取已上传的壁纸列表
     * @returns {Promise<WallpaperListResult[]>}
     */
    async listWallpapers(): Promise<WallpaperListResult[]> {
        return this.fetchJson<WallpaperListResult[]>(`${this.baseUrl}/api/wallpapers`);
    }

    /**
     * 删除指定壁纸
     * @param {string} filename 文件名
     */
    async deleteWallpaper(filename: string): Promise<WallpaperDeleteResult> {
        return this.fetchJson<WallpaperDeleteResult>(`${this.baseUrl}/api/wallpapers/${encodeURIComponent(filename)}`, {
            method: "DELETE",
        });
    }

    /**
     * 从 URL 获取壁纸
     * @param {string} url 壁纸 URL
     * @returns {Promise<WallpaperUploadResult>} 上传后的文件名
     */
    async fetchWallpaperByUrl(url: string): Promise<WallpaperUploadResult> {
        return this.fetchJson<WallpaperUploadResult>(`${this.baseUrl}/api/wallpapers/from-url`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ url }),
        });
    }

    // ===== 待办 =====

    /**
     * 列出任务（可按筛选条件过滤）。
     *
     * 筛选字段与后端 `GET /api/tasks` 的 query 参数一一对应；缺省字段
     * 不下发，由后端按自己的默认值处理。
     */
    async listTasks(filter?: TaskListFilter): Promise<TaskDTO[]> {
        const params = new URLSearchParams();
        if (filter) {
            if (filter.status !== undefined) params.set("status", filter.status);
            if (filter.parent_id !== undefined) params.set("parent_id", String(filter.parent_id));
            if (filter.project_id !== undefined) params.set("project_id", String(filter.project_id));
            if (filter.tag !== undefined) params.set("tag", filter.tag);
            if (filter.q !== undefined) params.set("q", filter.q);
            if (filter.due_from !== undefined) params.set("due_from", filter.due_from);
            if (filter.due_to !== undefined) params.set("due_to", filter.due_to);
            if (filter.scheduled_from !== undefined) params.set("scheduled_from", String(filter.scheduled_from));
            if (filter.scheduled_to !== undefined) params.set("scheduled_to", String(filter.scheduled_to));
            if (filter.blocked !== undefined) params.set("blocked", String(filter.blocked));
            if (filter.include_archived !== undefined) params.set("include_archived", String(filter.include_archived));
            if (filter.limit !== undefined) params.set("limit", String(filter.limit));
            if (filter.offset !== undefined) params.set("offset", String(filter.offset));
        }
        const qs = params.toString();
        return this.fetchJson<TaskDTO[]>(`${this.baseUrl}/api/tasks${qs ? `?${qs}` : ""}`);
    }

    /** 取单条任务(含子任务)。 */
    async getTask(id: number): Promise<TaskDTO> {
        return this.fetchJson<TaskDTO>(`${this.baseUrl}/api/tasks/${id}`);
    }

    /**
     * 直接创建任务。
     *
     *  v11:ConflictGuard 要求 mutation 带 version。create 任务尚未存在,
     *  带 `If-Match: "0"` + body version=0 满足中间件。
     */
    async createTask(input: TaskCreateInput): Promise<TaskDTO> {
        return this.fetchJson<TaskDTO>(`${this.baseUrl}/api/tasks`, {
            method: "POST",
            headers: {
                "Content-Type": "application/json",
                "If-Match": '"0"',
            },
            body: JSON.stringify({ version: 0, ...input }),
        });
    }

    /**
     * 局部更新任务(指针语义)。
     *
     *  v11:patch 必须包含 version(从 task.version 读取),既走 If-Match header
     *  也回填到 body,handler 通过 middleware.GetVersion(c) 取值做乐观锁。
     *
     *  tags 传标签名数组(后端按名称全量替换);传 null 清空标签。
     */
    async updateTask(id: number, patch: TaskPatch): Promise<TaskDTO> {
        const { version } = patch;
        const headers: Record<string, string> = { "Content-Type": "application/json" };
        if (typeof version === "number") {
            headers["If-Match"] = `"${version}"`;
        }
        return this.fetchJson<TaskDTO>(`${this.baseUrl}/api/tasks/${id}`, {
            method: "PATCH",
            headers,
            body: JSON.stringify(patch),
        });
    }

    /** 删除任务。
     *
     *  v11:ConflictGuard 要求 mutation 带 version;handler TaskDelete 当前未
     *  使用 version 做业务校验,但中间件强制 0/缺版本 400。
     */
    async deleteTask(id: number, version: number): Promise<void> {
        // 后端成功返回 204(无 body)，必须走 request 而不是 fetchJson。
        await this.request(`${this.baseUrl}/api/tasks/${id}`, {
            method: "DELETE",
            headers: { "If-Match": `"${version}"` },
        });
    }

    /** 切换子任务完成状态。
     *
     *  v11:子任务行有自己的 version —— 必须传子任务的 version，传父任务的
     *  version 会稳定 409（历史 bug）。
     */
    async toggleSubtask(
        taskId: number,
        subId: number,
        status: "active" | "done",
        version: number,
    ): Promise<void> {
        await this.updateSubtask(taskId, subId, { status }, version);
    }

    /** 更新子任务（标题 / 分钟数 / 状态）。version = 子任务自己的 version。 */
    async updateSubtask(
        taskId: number,
        subId: number,
        patch: { title?: string; estimated_minutes?: number; status?: "active" | "done" | "archived" },
        version: number,
    ): Promise<void> {
        // 204 No Content → 用 request（空 body 不能走 fetchJson）。
        await this.request(`${this.baseUrl}/api/tasks/${taskId}/subtasks/${subId}`, {
            method: "PATCH",
            headers: {
                "Content-Type": "application/json",
                "If-Match": `"${version}"`,
            },
            body: JSON.stringify({ version, ...patch }),
        });
    }

    /** 新增子任务。返回带 id / version 的子任务，便于继续编辑。 */
    async createSubtask(
        taskId: number,
        body: { title: string; estimated_minutes: number; order_index: number },
        version: number,
    ): Promise<SubtaskDTO> {
        return this.fetchJson<SubtaskDTO>(`${this.baseUrl}/api/tasks/${taskId}/subtasks`, {
            method: "POST",
            headers: {
                "Content-Type": "application/json",
                "If-Match": `"${version}"`,
            },
            body: JSON.stringify({ version, ...body }),
        });
    }

    /** 删除子任务。version 用于通过 ConflictGuard（DELETE 语义上不看具体值）。 */
    async deleteSubtask(taskId: number, subId: number, version: number): Promise<void> {
        await this.request(`${this.baseUrl}/api/tasks/${taskId}/subtasks/${subId}`, {
            method: "DELETE",
            headers: { "If-Match": `"${version}"` },
        });
    }

    /** 局部更新 5 维评分(pointer 语义)。
     *
     *  v11:走 PATCH /api/tasks/:id/scores,ConflictGuard 强制 version。
     *  优先 If-Match header(ETag 风格,handler 优先级 > body)。
     *  body 仍然带 version,作为 fallback 满足中间件的 body-peek 探测。
     *  409 由后端返回 `{"code":"version_conflict"}`,此处统一抛 VersionConflictError
     *  供上层 (ScoreEditPanel) 做有界重试或冲突横幅。
     */
    async patchTaskScores(id: number, body: TaskScoresPatch): Promise<TaskDTO> {
        const { version, ...fields } = body;
        const payload = { version, ...fields };
        return this.fetchJson<TaskDTO>(`${this.baseUrl}/api/tasks/${id}/scores`, {
            method: "PATCH",
            headers: {
                "Content-Type": "application/json",
                "If-Match": `"${version}"`,
            },
            body: JSON.stringify(payload),
        });
    }

    // ===== 项目 / 标签 =====

    /**
     * 项目列表。
     *
     * include_archived 缺省不下发（后端默认不含归档项目）。
     */
    async listProjects(includeArchived?: boolean): Promise<ProjectDTO[]> {
        const qs =
            includeArchived === undefined ? "" : `?include_archived=${includeArchived ? "true" : "false"}`;
        return this.fetchJson<ProjectDTO[]>(`${this.baseUrl}/api/projects${qs}`);
    }

    /** 创建项目。新建实体还没有版本，用 `If-Match: "0"` 过闸门。 */
    async createProject(input: {
        name: string;
        color?: string;
        order_index?: number;
    }): Promise<ProjectDTO> {
        return this.fetchJson<ProjectDTO>(`${this.baseUrl}/api/projects`, {
            method: "POST",
            headers: {
                "Content-Type": "application/json",
                "If-Match": '"0"',
            },
            body: JSON.stringify(input),
        });
    }

    /** 更新项目（含归档）。version 走 If-Match header 做乐观锁。 */
    async updateProject(
        id: number,
        patch: { name?: string; color?: string; order_index?: number; archived?: boolean },
        version: number,
    ): Promise<ProjectDTO> {
        return this.fetchJson<ProjectDTO>(`${this.baseUrl}/api/projects/${id}`, {
            method: "PATCH",
            headers: {
                "Content-Type": "application/json",
                "If-Match": `"${version}"`,
            },
            body: JSON.stringify({ ...patch, version }),
        });
    }

    /** 删除项目。version 走 If-Match header 做乐观锁。 */
    async deleteProject(id: number, version: number): Promise<void> {
        await this.request(`${this.baseUrl}/api/projects/${id}`, {
            method: "DELETE",
            headers: { "If-Match": `"${version}"` },
        });
    }

    /** 标签列表。 */
    async listTags(): Promise<TagDTO[]> {
        return this.fetchJson<TagDTO[]>(`${this.baseUrl}/api/tags`);
    }

    /** 创建标签。颜色缺省时由后端取默认色。 */
    async createTag(input: { name: string; color?: string }): Promise<TagDTO> {
        return this.fetchJson<TagDTO>(`${this.baseUrl}/api/tags`, {
            method: "POST",
            headers: {
                "Content-Type": "application/json",
                "If-Match": '"0"',
            },
            body: JSON.stringify(input),
        });
    }

    /** 删除标签。version 走 If-Match header 做乐观锁。 */
    async deleteTag(id: number, version: number): Promise<void> {
        await this.request(`${this.baseUrl}/api/tags/${id}`, {
            method: "DELETE",
            headers: { "If-Match": `"${version}"` },
        });
    }

    // ===== 导入导出 / 统计 =====

    /**
     * 导出任务。
     *
     * 后端按 format 返回 JSON 或 Markdown —— 两种都是**文本**，所以这里
     * 读 text() 而不是 json()（json 走 json() 会把对象化，调用方要的是
     * 可直接落盘的文件内容）。
     */
    async exportTasks(format: "json" | "markdown"): Promise<string> {
        const res = await fetch(
            `${this.baseUrl}/api/tasks/export?format=${encodeURIComponent(format)}`,
        );
        if (!res.ok) {
            throw await responseError(res);
        }
        return res.text();
    }

    /**
     * 导入任务（只新增不覆盖）。
     *
     * 逐条错误不改变 HTTP 状态码，错误明细在返回值的 errors 里。
     */
    async importTasks(format: "json" | "markdown", data: string): Promise<ImportResultDTO> {
        return this.fetchJson<ImportResultDTO>(`${this.baseUrl}/api/tasks/import`, {
            method: "POST",
            headers: {
                "Content-Type": "application/json",
                "If-Match": '"0"',
            },
            body: JSON.stringify({ format, data }),
        });
    }

    /** 待办统计。日期范围缺省时由后端取近 30 天。 */
    async getTaskStats(range?: { from?: string; to?: string }): Promise<TaskStatsDTO> {
        const params = new URLSearchParams();
        if (range?.from !== undefined) params.set("from", range.from);
        if (range?.to !== undefined) params.set("to", range.to);
        const qs = params.toString();
        return this.fetchJson<TaskStatsDTO>(`${this.baseUrl}/api/stats/tasks${qs ? `?${qs}` : ""}`);
    }

    /** 专注统计。group_by 缺省时后端按 task 分组。 */
    async getFocusStats(params: {
        from?: string;
        to?: string;
        group_by?: "task" | "project" | "day";
    }): Promise<FocusStatsDTO> {
        const query = new URLSearchParams();
        if (params.from !== undefined) query.set("from", params.from);
        if (params.to !== undefined) query.set("to", params.to);
        if (params.group_by !== undefined) query.set("group_by", params.group_by);
        const qs = query.toString();
        return this.fetchJson<FocusStatsDTO>(`${this.baseUrl}/api/stats/focus${qs ? `?${qs}` : ""}`);
    }

    // ===== Scheduler (Task 9) =====

    /**
     * runSchedulePreview —— POST /api/schedule/run (mode=preview)。
     *
     * 返回后端 `scheduler.Plan` 的原样 JSON(PascalCase 键)。不落库。
     * 走 fetchJson → 继承 ConflictGuard 的 If-Match 注入(Task 8 retrofit)。
     */
    async runSchedulePreview(date: string): Promise<SchedulerPlan> {
        return this.fetchJson<SchedulerPlan>(`${this.baseUrl}/api/schedule/run`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ date, mode: "preview" }),
        });
    }

    /**
     * runScheduleApply —— POST /api/schedule/run (mode=apply)。
     *
     * 服务端在事务内乐观锁写入 preview 出来的 placements(任一冲突 → 409 全滚)。
     * 走 fetchJson → 继承 If-Match 注入。
     */
    async runScheduleApply(date: string): Promise<SchedulerPlan> {
        return this.fetchJson<SchedulerPlan>(`${this.baseUrl}/api/schedule/run`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ date, mode: "apply" }),
        });
    }

    /**
     * applySchedulePlacements —— POST /api/schedule/apply。
     *
     * 客户端显式提交要落库的 placements(带各自 version)。事务性:任一
     * version 冲突 → 后端 409 全事务回滚,这里抛 VersionConflictError 供上层
     * 展示冲突并刷新。
     *
     * `fetchJson` 统一把 409 映射成 VersionConflictError；显式补 ConflictGuard
     * 要求的 `If-Match`（scheduler 无 per-resource 版本语义，送 `"0"`）。
     */
    async applySchedulePlacements(
        placements: ScheduleApplyPlacement[],
    ): Promise<{ applied: number }> {
        return this.fetchJson<{ applied: number }>(`${this.baseUrl}/api/schedule/apply`, {
            method: "POST",
            headers: {
                "Content-Type": "application/json",
                "If-Match": '"0"',
            },
            body: JSON.stringify({ placements }),
        });
    }
}
