/**
 * TaskListView —— 待办列表视图。
 *
 * 按状态分组展示 inbox / active / done；archived 任务只在筛选把它们带回来时
 * 额外成组显示。每行支持完成/重开、编辑、删除，以及展开的子任务切换。
 */

import { t } from "../../utils/i18n";
import {
  CheckIconComponent,
  PencilIconComponent,
  TrashIconComponent,
} from "../../utils/icons";
import type { SubtaskDTO, TaskDTO } from "../../types/tasks";

export interface TaskListViewProps {
  tasks: TaskDTO[];
  onEdit: (task: TaskDTO) => void;
  onComplete: (task: TaskDTO) => void;
  onDelete: (task: TaskDTO) => void;
  onToggleSubtask: (task: TaskDTO, subtask: SubtaskDTO) => void;
}

const BASE_GROUPS: { status: TaskDTO["status"]; labelKey: string }[] = [
  { status: "inbox", labelKey: "tasks.group_inbox" },
  { status: "active", labelKey: "tasks.group_active" },
  { status: "done", labelKey: "tasks.group_done" },
];

function formatUnix(sec: number): string {
  const d = new Date(sec * 1000);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** 待办列表视图：按 inbox / active / done（及筛选带入的 archived）分组展示。 */
export function TaskListView({
  tasks,
  onEdit,
  onComplete,
  onDelete,
  onToggleSubtask,
}: TaskListViewProps) {
  const groups = tasks.some((task) => task.status === "archived")
    ? [...BASE_GROUPS, { status: "archived" as const, labelKey: "tasks.group_archived" }]
    : BASE_GROUPS;

  return (
    <div className="space-y-5" data-testid="task-list-view">
      {groups.map((group) => {
        const groupTasks = tasks.filter((task) => task.status === group.status);
        if (groupTasks.length === 0) return null;
        return (
          <section
            key={group.status}
            data-testid={`task-group-${group.status}`}
            aria-label={t(group.labelKey)}
          >
            <h2 className="m-0 mb-2 text-base font-semibold text-[var(--my-on-surface)]">
              {t(group.labelKey)}
            </h2>
            <ul className="m-0 list-none space-y-2 p-0">
              {groupTasks.map((task) => {
                const done = task.status === "done";
                return (
                  <li
                    key={task.id}
                    data-testid={`task-item-${task.id}`}
                    className="my-surface-card rounded-xl p-3"
                  >
                    <div className="flex items-start gap-2 sm:gap-3">
                      <button
                        type="button"
                        className={`my-filter-btn h-9 w-9 shrink-0 justify-center ${
                          done ? "my-filter-btn-active" : ""
                        }`}
                        aria-label={done ? t("tasks.reopen") : t("tasks.complete")}
                        aria-pressed={done}
                        data-testid={`task-complete-${task.id}`}
                        onClick={() => onComplete(task)}
                      >
                        {done && <CheckIconComponent className="h-4 w-4" />}
                      </button>

                      <div className="min-w-0 flex-1 space-y-1">
                        <button
                          type="button"
                          className={`block max-w-full break-words text-left text-sm font-medium ${
                            done
                              ? "text-[var(--my-on-surface-variant)] line-through"
                              : "text-[var(--my-on-surface)]"
                          }`}
                          data-testid={`task-open-${task.id}`}
                          onClick={() => onEdit(task)}
                        >
                          {task.title}
                        </button>

                        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-[var(--my-on-surface-variant)]">
                          {task.project && (
                            <span
                              className="inline-flex items-center gap-1 rounded-full border border-[color-mix(in_oklab,var(--my-outline)_45%,transparent)] px-2 py-0.5"
                              data-testid={`task-project-${task.id}`}
                            >
                              <span
                                className="h-2 w-2 rounded-full"
                                style={{ backgroundColor: task.project.color }}
                              />
                              {task.project.name}
                            </span>
                          )}
                          {(task.tags ?? []).map((tag) => (
                            <span
                              key={tag.id}
                              className="rounded-full bg-[color-mix(in_oklab,var(--my-outline)_18%,transparent)] px-2 py-0.5"
                              data-testid={`task-tag-${task.id}-${tag.id}`}
                            >
                              {tag.name}
                            </span>
                          ))}
                          {task.due_date && (
                            <span data-testid={`task-due-${task.id}`}>
                              {t("tasks.due_short")}: {task.due_date}
                            </span>
                          )}
                          {typeof task.scheduled_start === "number" && (
                            <span data-testid={`task-scheduled-${task.id}`}>
                              {t("tasks.scheduled_short")}:{" "}
                              {formatUnix(task.scheduled_start)}
                            </span>
                          )}
                          {task.recurrence_rule && (
                            <span data-testid={`task-recurring-${task.id}`}>
                              {t("tasks.recurring")}
                            </span>
                          )}
                        </div>

                        {(task.subtasks ?? []).length > 0 && (
                          <ul
                            className="m-0 mt-2 list-none space-y-1 border-t border-[color-mix(in_oklab,var(--my-outline)_25%,transparent)] p-0 pt-2"
                            data-testid={`subtasks-${task.id}`}
                          >
                            {(task.subtasks ?? []).map((sub) => {
                              const subDone = sub.status === "done";
                              return (
                                <li key={sub.id} className="flex items-center gap-2">
                                  <button
                                    type="button"
                                    className={`my-filter-btn h-7 w-7 shrink-0 justify-center ${
                                      subDone ? "my-filter-btn-active" : ""
                                    }`}
                                    aria-label={t("tasks.subtask_complete")}
                                    aria-pressed={subDone}
                                    data-testid={`subtask-toggle-${sub.id}`}
                                    onClick={() => onToggleSubtask(task, sub)}
                                  >
                                    {subDone && <CheckIconComponent className="h-3 w-3" />}
                                  </button>
                                  <span
                                    className={`text-xs ${
                                      subDone
                                        ? "text-[var(--my-on-surface-variant)] line-through"
                                        : "text-[var(--my-on-surface)]"
                                    }`}
                                  >
                                    {sub.title}
                                  </span>
                                </li>
                              );
                            })}
                          </ul>
                        )}
                      </div>

                      <div className="flex shrink-0 items-center gap-1">
                        <button
                          type="button"
                          className="btn btn-ghost btn-sm btn-circle"
                          aria-label={t("tasks.edit")}
                          data-testid={`task-edit-${task.id}`}
                          onClick={() => onEdit(task)}
                        >
                          <PencilIconComponent className="h-4 w-4" />
                        </button>
                        <button
                          type="button"
                          className="btn btn-ghost btn-sm btn-circle text-error"
                          aria-label={t("tasks.delete")}
                          data-testid={`task-delete-${task.id}`}
                          onClick={() => onDelete(task)}
                        >
                          <TrashIconComponent className="h-4 w-4" />
                        </button>
                      </div>
                    </div>
                  </li>
                );
              })}
            </ul>
          </section>
        );
      })}
    </div>
  );
}
