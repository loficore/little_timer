/**
 * useTasks —— 待办页的数据与筛选状态管理。
 *
 * - 按 `filter` 拉取任务列表（filter 变化自动重新拉取），同时加载项目（含归档）
 *   与标签，供筛选栏 / 编辑弹窗 / 项目与标签管理复用。
 * - 写操作成功后在内部 `refresh()` 拿最新 version；
 * - 遇 409（`VersionConflictError`）时 toast 提示并 `refresh()`，把最新数据交还界面；
 * - 其它错误记录到 `error` 并 toast。
 */

import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { getAPIClient } from "../utils/apiClientSingleton";
import { ApiError, VersionConflictError } from "../utils/apiClient";
import { showToast } from "../components/common/Toast";
import { t } from "../utils/i18n";
import { logError } from "../utils/logger";
import type {
  ProjectDTO,
  TagDTO,
  TaskCreateInput,
  TaskDTO,
  TaskListFilter,
  TaskPatch,
} from "../types/tasks";

export interface UseTasks {
  tasks: TaskDTO[];
  projects: ProjectDTO[];
  tags: TagDTO[];
  loading: boolean;
  error: string | null;
  filter: TaskListFilter;
  setFilter: (next: TaskListFilter) => void;
  refresh: () => Promise<void>;
  createTask: (input: TaskCreateInput) => Promise<void>;
  updateTask: (id: number, patch: TaskPatch) => Promise<void>;
  completeTask: (task: TaskDTO) => Promise<void>;
  deleteTask: (task: TaskDTO) => Promise<void>;
  createProject: (input: { name: string; color?: string }) => Promise<void>;
  updateProject: (
    id: number,
    patch: { name?: string; color?: string; order_index?: number; archived?: boolean },
    version: number,
  ) => Promise<void>;
  deleteProject: (id: number, version: number) => Promise<void>;
  createTag: (input: { name: string; color?: string }) => Promise<void>;
  deleteTag: (id: number, version: number) => Promise<void>;
}

/** 从错误对象上提取后端稳定 code（VersionConflictError / ApiError）。 */
function errorCodeOf(err: unknown): string | undefined {
  if (err instanceof VersionConflictError || err instanceof ApiError) {
    return err.code;
  }
  return undefined;
}

/**
 * 409 时用 getTask(id) 拉最新 version 并重发一次；第二次仍冲突就把
 * VersionConflictError 原样抛出（交给 runMutation 走 toast + refresh）。
 * `code === "task_blocked"` 是依赖阻塞而非版本冲突，直接抛出、不重试。
 */
export async function withConflictRetry<T>(
  taskId: number,
  initialVersion: number,
  submit: (version: number) => Promise<T>,
): Promise<T> {
  try {
    return await submit(initialVersion);
  } catch (err) {
    if (
      !(err instanceof VersionConflictError) ||
      err.code === "task_blocked"
    ) {
      throw err;
    }
    const fresh = await getAPIClient().getTask(taskId);
    return await submit(fresh.version);
  }
}

/** 待办页数据 / 筛选状态与写操作 hook。 */
export function useTasks(): UseTasks {
  const [tasks, setTasks] = useState<TaskDTO[]>([]);
  const [projects, setProjects] = useState<ProjectDTO[]>([]);
  const [tags, setTags] = useState<TagDTO[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [filter, setFilterState] = useState<TaskListFilter>({});

  const filterRef = useRef<TaskListFilter>(filter);
  filterRef.current = filter;

  const refresh = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const api = getAPIClient();
      const [taskList, projectList, tagList] = await Promise.all([
        api.listTasks(filterRef.current),
        api.listProjects(true),
        api.listTags(),
      ]);
      setTasks(Array.isArray(taskList) ? taskList : []);
      setProjects(Array.isArray(projectList) ? projectList : []);
      setTags(Array.isArray(tagList) ? tagList : []);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setError(msg);
      logError("useTasks.refresh failed", new Error(msg));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [filter, refresh]);

  const setFilter = useCallback((next: TaskListFilter) => {
    setFilterState(next);
  }, []);

  const runMutation = useCallback(
    async (action: () => Promise<unknown>) => {
      try {
        await action();
        await refresh();
      } catch (err) {
        const code = errorCodeOf(err);
        // 重名等业务校验错误：只给专门文案，不当成版本冲突刷新列表。
        if (code === "project_name_taken") {
          showToast(t("tasks.project_name_taken"), "error");
          return;
        }
        if (code === "tag_name_taken") {
          showToast(t("tasks.tag_name_taken"), "error");
          return;
        }
        if (err instanceof VersionConflictError) {
          showToast(
            code === "task_blocked" ? t("tasks.blocked") : t("tasks.conflict"),
            "error",
          );
          await refresh();
        } else {
          const msg = err instanceof Error ? err.message : String(err);
          setError(msg);
          showToast(msg || t("common.save_fail"), "error");
        }
      }
    },
    [refresh],
  );

  const createTask = useCallback(
    (input: TaskCreateInput) =>
      runMutation(() => getAPIClient().createTask(input)),
    [runMutation],
  );

  const updateTask = useCallback(
    (id: number, patch: TaskPatch) =>
      runMutation(() =>
        withConflictRetry(id, patch.version ?? 0, (version) =>
          getAPIClient().updateTask(id, { ...patch, version }),
        ),
      ),
    [runMutation],
  );

  const completeTask = useCallback(
    (task: TaskDTO) => {
      const status = task.status === "done" ? "active" : "done";
      return runMutation(() =>
        withConflictRetry(task.id, task.version, (version) =>
          getAPIClient().updateTask(task.id, { version, status }),
        ),
      );
    },
    [runMutation],
  );

  const deleteTask = useCallback(
    (task: TaskDTO) =>
      runMutation(async () => {
        try {
          await withConflictRetry(task.id, task.version, (version) =>
            getAPIClient().deleteTask(task.id, version),
          );
        } catch (err) {
          // 409 后 getTask 404：任务已被别人删掉，视为删除成功。
          if (err instanceof ApiError && err.status === 404) {
            return;
          }
          throw err;
        }
      }),
    [runMutation],
  );

  const createProject = useCallback(
    (input: { name: string; color?: string }) =>
      runMutation(() => getAPIClient().createProject(input)),
    [runMutation],
  );

  const updateProject = useCallback(
    (
      id: number,
      patch: { name?: string; color?: string; order_index?: number; archived?: boolean },
      version: number,
    ) => runMutation(() => getAPIClient().updateProject(id, patch, version)),
    [runMutation],
  );

  const deleteProject = useCallback(
    (id: number, version: number) =>
      runMutation(() => getAPIClient().deleteProject(id, version)),
    [runMutation],
  );

  const createTag = useCallback(
    (input: { name: string; color?: string }) =>
      runMutation(() => getAPIClient().createTag(input)),
    [runMutation],
  );

  const deleteTag = useCallback(
    (id: number, version: number) =>
      runMutation(() => getAPIClient().deleteTag(id, version)),
    [runMutation],
  );

  return {
    tasks,
    projects,
    tags,
    loading,
    error,
    filter,
    setFilter,
    refresh,
    createTask,
    updateTask,
    completeTask,
    deleteTask,
    createProject,
    updateProject,
    deleteProject,
    createTag,
    deleteTag,
  };
}
