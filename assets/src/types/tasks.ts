/**
 * 待办前端类型(与后端 DTO 对齐)。
 */

export interface SubtaskDTO {
  id: number;
  task_id: number;
  title: string;
  status: "active" | "done" | "archived";
  estimated_minutes: number;
  order_index: number;
  /** 子任务自己的乐观锁版本（不是父任务的）。 */
  version: number;
}

export interface TaskDTO {
  id: number;
  parent_id?: number | null;
  title: string;
  notes?: string;
  status: "inbox" | "active" | "done" | "archived";
  due_date?: string | null;
  scheduled_start?: number | null;
  scheduled_end?: number | null;
  pinned: boolean;
  estimated_minutes: number;
  order_index: number;
  source: string;
  subtasks?: SubtaskDTO[];
  // v11:乐观锁版本号(server 每次 UpdateTask ++)。所有 mutation 必须带回。
  version: number;
  // v11:5 维调度评分(scheduler §3.1)。context_tag 用户可改;
  // priority/urgency/energy 同上;blocked_by 仅用户显式标。
  priority_score: number;
  urgency_score: number;
  energy_required: number;
  context_tag: string;
  blocked_by?: number[];
  created_at: string;
  updated_at: string;
  // v13:项目 / 标签 / 完成时间 / 重复规则。
  // `project` 与 `tags` 是后端展开的只读摘要;`project_id` 是可写的外键。
  project_id?: number | null;
  project?: TaskProjectDTO | null;
  tags?: TaskTagDTO[];
  completed_at?: string | null;
  recurrence_rule?: string;
  recurrence_count?: number;
  recurrence_until?: string | null;
  recurrence_series_id?: number | null;
  /** 重复任务完成后生成的下一实例 ID(未触发重复时缺省)。 */
  next_task_id?: number | null;
}

// ===== 项目 / 标签 =====

/**
 * ProjectDTO —— `GET/POST/PATCH /api/projects` 的项目形状。
 *
 * `archived_at` 有值表示项目已归档(列表默认不含归档项目)。
 */
export interface ProjectDTO {
  id: number;
  name: string;
  color: string;
  order_index: number;
  archived_at?: string;
  version: number;
  created_at: string;
  updated_at: string;
}

/**
 * TagDTO —— `GET/POST /api/tags` 的标签形状。
 */
export interface TagDTO {
  id: number;
  name: string;
  color: string;
  version: number;
}

/** TaskDTO 内嵌的简化项目摘要 `{id,name,color}`。 */
export interface TaskProjectDTO {
  id: number;
  name: string;
  color: string;
}

/** TaskDTO 内嵌的简化标签摘要 `{id,name,color}`。 */
export interface TaskTagDTO {
  id: number;
  name: string;
  color: string;
}

// ===== 任务请求体 / 筛选条件 =====

/**
 * TaskListFilter —— `GET /api/tasks` 的查询参数。
 *
 * 字段与后端 `handlers.TaskList` 接受的 query 一一对应;缺省字段不下发,
 * 由后端按自己的默认值处理。
 */
export interface TaskListFilter {
  /** 状态过滤(inbox/active/done/archived)。 */
  status?: string;
  /** 父任务 ID 过滤（只列出该任务的子任务）。 */
  parent_id?: number;
  /** 项目 ID 过滤。 */
  project_id?: number;
  /** 标签名过滤(不是 ID)。 */
  tag?: string;
  /** 标题 / 备注关键词。 */
  q?: string;
  /** 截止日期下界(YYYY-MM-DD)。 */
  due_from?: string;
  /** 截止日期上界(YYYY-MM-DD)。 */
  due_to?: string;
  /** 排期开始下界(unix 秒)。 */
  scheduled_from?: number;
  /** 排期开始上界(unix 秒)。 */
  scheduled_to?: number;
  /** 只看被未完成任务阻塞的任务。 */
  blocked?: boolean;
  /** 是否包含已归档任务。 */
  include_archived?: boolean;
  /** 分页:条数上限。 */
  limit?: number;
  /** 分页:偏移量。 */
  offset?: number;
}

/**
 * TaskCreateInput —— `POST /api/tasks` 的请求体。
 *
 * 只有 `title` 必填;其余缺省字段不下发(后端按缺省值建任务)。
 * `tags` 收标签**名称**数组,后端自动创建缺失的标签。
 */
export interface TaskCreateInput {
  title: string;
  notes?: string;
  project_id?: number | null;
  tags?: string[];
  due_date?: string | null;
  scheduled_start?: number | null;
  scheduled_end?: number | null;
  estimated_minutes?: number;
  priority_score?: number;
  urgency_score?: number;
  energy_required?: number;
  context_tag?: string;
  blocked_by?: number[];
  parent_id?: number | null;
  recurrence_rule?: string;
  recurrence_count?: number;
  recurrence_until?: string | null;
}

/**
 * TaskPatch —— `PATCH /api/tasks/:id` 的请求体(指针语义)。
 *
 * 与 `Partial<TaskDTO>` 的唯一差别是 `tags`:读侧 `TaskDTO.tags` 是
 * `{id,name,color}` 对象数组,写侧只接受标签**名称**数组(后端按名称
 * 全量替换)。version 必须带回(乐观锁),缺省时由后端闸门拒绝。
 */
export type TaskPatch = Partial<Omit<TaskDTO, "tags">> & {
  version?: number;
  tags?: string[];
};

// ===== 统计 / 导入导出 =====

/** 某一天的任务完成数量。 */
export interface TaskDayCountDTO {
  date: string;
  count: number;
}

/** 项目维度的完成与未完成数量。 */
export interface TaskProjectCountDTO {
  project_id: number;
  name: string;
  completed: number;
  open: number;
}

/** 标签维度的完成与未完成数量。 */
export interface TaskTagCountDTO {
  tag_id: number;
  name: string;
  completed: number;
  open: number;
}

/**
 * TaskStatsDTO —— `GET /api/stats/tasks` 的响应。
 */
export interface TaskStatsDTO {
  created: number;
  completed: number;
  overdue_open: number;
  completion_by_day: TaskDayCountDTO[];
  by_project: TaskProjectCountDTO[];
  by_tag: TaskTagCountDTO[];
}

/** 专注统计的一个分组项(无关联任务/项目的会话归入 key="unassigned")。 */
export interface FocusEntryDTO {
  key: string;
  label: string;
  seconds: number;
}

/**
 * FocusStatsDTO —— `GET /api/stats/focus` 的响应。
 */
export interface FocusStatsDTO {
  total_seconds: number;
  entries: FocusEntryDTO[];
}

/** 单条导入错误:Markdown 用 `line`,JSON 用 `index`(均从 1 起)。 */
export interface ImportErrorDTO {
  line?: number;
  index?: number;
  message: string;
}

/**
 * ImportResultDTO —— `POST /api/tasks/import` 的响应。
 *
 * 即使存在逐条错误也返回 200;已成功的条目保留。
 */
export interface ImportResultDTO {
  created_tasks: number;
  created_subtasks: number;
  created_projects: number;
  created_tags: number;
  errors: ImportErrorDTO[];
}

// ===== Scheduler（Task 9）=====

/**
 * SchedulerPlacement —— `POST /api/schedule/run` 返回的单个 placement。
 *
 * ⚠️ 关键决策（PascalCase vs camelCase）：
 * `scheduler.Placement`（Go）**没有 json tag**，`encoding/json` 会按导出字段名
 * 原样输出，即 `TaskID` / `ScheduledStart` / `ScheduledEnd` / `Reason`。
 * 因此前端类型直接采用 **PascalCase** 与后端保持一致，避免在 apiClient 层
 * 维护一层易漏字段的适配器。显示层需要的 camelCase 在组件边界内自行转换。
 */
export interface SchedulerPlacement {
  TaskID: number;
  ScheduledStart: number; // unix 秒
  ScheduledEnd: number; // unix 秒
  Reason: string;
}

/**
 * SchedulerPlan —— `POST /api/schedule/run` 的响应。
 *
 * 同为 Go 默认 JSON 键（PascalCase）：`Date` / `Placements` /
 * `Unscheduled` / `Warnings`。
 */
export interface SchedulerPlan {
  Date: string; // YYYY-MM-DD
  Placements: SchedulerPlacement[];
  Unscheduled: number[]; // 排不下的 task id
  Warnings: string[];
}

/** 简名别名（对齐 Task 9 brief 的命名）。 */
export type Plan = SchedulerPlan;
export type Placement = SchedulerPlacement;

/**
 * ScheduleApplyPlacement —— `POST /api/schedule/apply` 的请求体单条。
 *
 * 注意：与响应不同，请求体由 handler 的 `schedulePlacement` 结构体显式声明了
 * snake_case json tag，因此这里必须是 snake_case。
 */
export interface ScheduleApplyPlacement {
  task_id: number;
  scheduled_start: number;
  scheduled_end: number;
  version: number;
}
