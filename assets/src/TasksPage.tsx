/**
 * TasksPage —— 待办页：列表/看板/日历视图切换 + 共享筛选栏 + 任务编辑弹窗 + 项目/标签管理。
 *
 * 顶栏只承载页名（R5）；空任务时由空态占据主内容区并提供引导 CTA（R4）；
 * 弹窗统一走共用 Modal 壳（R7）。
 */

import { useRef, useState } from "preact/hooks";
import type { SubtaskDTO, TaskDTO } from "./types/tasks";
import { useTasks } from "./hooks/useTasks";
import { TaskFilterBar } from "./components/Tasks/TaskFilterBar";
import { TaskListView } from "./components/Tasks/TaskListView";
import { TaskBoardView, type BoardStatus } from "./components/Tasks/TaskBoardView";
import { TaskCalendarView } from "./components/Tasks/TaskCalendarView";
import { TaskEditModal } from "./components/Tasks/TaskEditModal";
import { ProjectTagManager } from "./components/Tasks/ProjectTagManager";
import { ImportExportDialog } from "./components/Tasks/ImportExportDialog";
import { Modal } from "./components/common/Modal";
import { showToast } from "./components/common/Toast";
import { getAPIClient } from "./utils/apiClientSingleton";
import { VersionConflictError } from "./utils/apiClient";
import { t } from "./utils/i18n";
import { logError } from "./utils/logger";

type TasksView = "list" | "board" | "calendar";

const TASKS_VIEW_STORAGE_KEY = "tasks_view";

const VIEW_OPTIONS: { value: TasksView; labelKey: string }[] = [
  { value: "list", labelKey: "tasks.view_list" },
  { value: "board", labelKey: "tasks.view_board" },
  { value: "calendar", labelKey: "tasks.view_calendar" },
];

function readStoredView(): TasksView {
  try {
    const saved = localStorage.getItem(TASKS_VIEW_STORAGE_KEY);
    if (saved === "list" || saved === "board" || saved === "calendar") {
      return saved;
    }
  } catch {
    // localStorage 不可用时退回默认视图
  }
  return "list";
}

/** 待办页：列表/看板/日历视图、共享筛选栏、任务编辑弹窗与项目/标签管理入口。 */
export function TasksPage() {
  const {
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
  } = useTasks();

  const [editingTask, setEditingTask] = useState<TaskDTO | null>(null);
  const [pendingDeleteTask, setPendingDeleteTask] = useState<TaskDTO | null>(null);
  const [managerOpen, setManagerOpen] = useState(false);
  const [importExportOpen, setImportExportOpen] = useState(false);
  const [view, setView] = useState<TasksView>(readStoredView);
  const [newTitle, setNewTitle] = useState("");
  const [quickAddDue, setQuickAddDue] = useState<string | null>(null);
  const newTitleRef = useRef<HTMLInputElement>(null);

  const changeView = (next: TasksView) => {
    setView(next);
    try {
      localStorage.setItem(TASKS_VIEW_STORAGE_KEY, next);
    } catch {
      // 忽略存储失败，视图仍在当前会话生效
    }
  };

  const handleCreate = async (e: Event) => {
    e.preventDefault();
    const title = newTitle.trim();
    if (!title) return;
    await createTask(quickAddDue ? { title, due_date: quickAddDue } : { title });
    setNewTitle("");
    setQuickAddDue(null);
  };

  const handleCalendarCreateOn = (dateStr: string) => {
    setQuickAddDue(dateStr);
    newTitleRef.current?.focus();
  };

  const handleBoardMove = (task: TaskDTO, status: BoardStatus) => {
    void updateTask(task.id, { status, version: task.version });
  };

  const handleToggleSubtask = async (task: TaskDTO, sub: SubtaskDTO) => {
    const nextStatus = sub.status === "done" ? "active" : "done";
    try {
      await getAPIClient().toggleSubtask(task.id, sub.id, nextStatus, sub.version);
      await refresh();
    } catch (err) {
      if (err instanceof VersionConflictError) {
        showToast(t("tasks.conflict"), "error");
        await refresh();
      } else {
        const msg = err instanceof Error ? err.message : String(err);
        logError("TasksPage.toggleSubtask failed", new Error(msg));
        showToast(msg || t("common.save_fail"), "error");
      }
    }
  };

  const nonArchivedProjects = projects.filter((p) => !p.archived_at);

  return (
    <div className="flex flex-col flex-1 bg-transparent overflow-hidden">
      <header className="navbar my-topbar shrink-0 px-2 sm:px-3">
        <div className="flex-1 flex justify-center">
          <span className="my-topbar-title text-xl font-bold">
            {t("tasks.title")}
          </span>
        </div>
      </header>

      <div className="flex-1 overflow-y-auto px-4 sm:px-6 py-4">
        <div className="container mx-auto max-w-4xl space-y-4">
          <div
            className="flex flex-wrap items-center gap-2"
            role="group"
            aria-label={t("tasks.view_switch_label")}
          >
            {VIEW_OPTIONS.map((opt) => (
              <button
                key={opt.value}
                type="button"
                className={`my-filter-btn ${
                  view === opt.value ? "my-filter-btn-active" : ""
                }`}
                aria-pressed={view === opt.value}
                data-testid={`tasks-view-${opt.value}`}
                onClick={() => changeView(opt.value)}
              >
                {t(opt.labelKey)}
              </button>
            ))}
          </div>

          <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
            <form
              className="flex flex-1 gap-2"
              data-testid="task-quick-add"
              onSubmit={(e) => void handleCreate(e)}
            >
              <input
                ref={newTitleRef}
                className="my-input w-full flex-1"
                data-testid="task-new-title"
                aria-label={t("tasks.empty_cta")}
                placeholder={t("tasks.new_task_placeholder")}
                value={newTitle}
                onInput={(e) =>
                  setNewTitle((e.currentTarget as HTMLInputElement).value)
                }
              />
              <button
                type="submit"
                className="btn btn-primary shrink-0"
                data-testid="task-create-submit"
                disabled={!newTitle.trim()}
              >
                + {t("tasks.create")}
              </button>
            </form>
            <div className="flex shrink-0 items-center gap-2">
              <button
                type="button"
                className="btn btn-ghost"
                data-testid="tasks-open-import-export"
                onClick={() => setImportExportOpen(true)}
              >
                {t("tasks.import_export")}
              </button>
              <button
                type="button"
                className="btn btn-ghost"
                data-testid="open-project-tag-manager"
                onClick={() => setManagerOpen(true)}
              >
                {t("tasks.manage")}
              </button>
            </div>
          </div>

          {quickAddDue && (
            <div className="flex items-center gap-2 text-xs text-[var(--my-on-surface-variant)]">
              <span data-testid="task-new-due">
                {t("tasks.quick_add_due", { date: quickAddDue })}
              </span>
              <button
                type="button"
                className="btn btn-ghost btn-xs"
                data-testid="task-new-due-clear"
                aria-label={t("common.close")}
                onClick={() => setQuickAddDue(null)}
              >
                ×
              </button>
            </div>
          )}

          <TaskFilterBar
            filter={filter}
            projects={projects}
            tags={tags}
            onChange={setFilter}
          />

          {error && (
            <div className="alert alert-error" role="alert" data-testid="tasks-error">
              <span>{error}</span>
            </div>
          )}

          {loading && tasks.length === 0 ? (
            <p className="py-8 text-center text-sm text-[var(--my-on-surface-variant)]">
              {t("tasks.loading")}
            </p>
          ) : view === "board" ? (
            <TaskBoardView tasks={tasks} onMove={handleBoardMove} />
          ) : view === "calendar" ? (
            <TaskCalendarView
              tasks={tasks}
              onCreateOn={handleCalendarCreateOn}
              onEdit={(task) => setEditingTask(task)}
            />
          ) : tasks.length === 0 ? (
            <div
              className="my-surface-card flex flex-col items-center gap-3 rounded-2xl px-6 py-12 text-center"
              data-testid="tasks-empty"
            >
              <p className="m-0 text-base font-medium text-[var(--my-on-surface)]">
                {t("tasks.empty_title")}
              </p>
              <p className="m-0 text-sm text-[var(--my-on-surface-variant)]">
                {t("tasks.empty_desc")}
              </p>
              <button
                type="button"
                className="btn btn-primary"
                data-testid="tasks-empty-cta"
                onClick={() => newTitleRef.current?.focus()}
              >
                {t("tasks.empty_cta")}
              </button>
            </div>
          ) : (
            <TaskListView
              tasks={tasks}
              onEdit={(task) => setEditingTask(task)}
              onComplete={(task) => void completeTask(task)}
              onDelete={(task) => setPendingDeleteTask(task)}
              onToggleSubtask={(task, sub) => void handleToggleSubtask(task, sub)}
            />
          )}
        </div>
      </div>

      {editingTask && (
        <TaskEditModal
          task={editingTask}
          projects={nonArchivedProjects}
          tags={tags}
          onClose={() => setEditingTask(null)}
          onSaved={() => void refresh()}
        />
      )}

      {pendingDeleteTask && (
        <Modal
          title={t("tasks.delete_task_confirm")}
          onClose={() => setPendingDeleteTask(null)}
          testId="delete-task-confirm-modal"
          footer={
            <>
              <button
                type="button"
                className="btn btn-ghost"
                data-testid="delete-task-cancel"
                onClick={() => setPendingDeleteTask(null)}
              >
                {t("button.cancel")}
              </button>
              <button
                type="button"
                className="btn btn-error"
                data-testid="delete-task-confirm"
                onClick={() => {
                  const task = pendingDeleteTask;
                  setPendingDeleteTask(null);
                  void deleteTask(task);
                }}
              >
                {t("button.delete")}
              </button>
            </>
          }
        >
          <p className="m-0 text-sm text-[var(--my-on-surface-variant)]">
            {t("tasks.delete_task_confirm_desc")}
          </p>
        </Modal>
      )}

      <ImportExportDialog
        open={importExportOpen}
        onClose={() => setImportExportOpen(false)}
        onImported={() => refresh()}
      />

      {managerOpen && (
        <Modal
          title={t("tasks.manage")}
          onClose={() => setManagerOpen(false)}
          testId="project-tag-manager-modal"
          widthClass="max-w-xl"
          footer={
            <button
              type="button"
              className="btn btn-ghost"
              onClick={() => setManagerOpen(false)}
            >
              {t("button.close")}
            </button>
          }
        >
          <ProjectTagManager
            projects={projects}
            tags={tags}
            onCreateProject={createProject}
            onUpdateProject={updateProject}
            onDeleteProject={deleteProject}
            onCreateTag={createTag}
            onDeleteTag={deleteTag}
          />
        </Modal>
      )}
    </div>
  );
}
