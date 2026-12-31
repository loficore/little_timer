/**
 * TaskBoardView —— 待办看板视图。
 *
 * 三列：收集箱 / 待办(active) / 已完成；不展示归档任务。
 * 卡片支持 HTML5 拖拽，放到其它列时调用 `onMove(task, status)`，
 * 版本冲突等错误处理由上层（TasksPage / useTasks）负责。
 */

import { useRef } from "preact/hooks";
import { t } from "../../utils/i18n";
import type { TaskDTO } from "../../types/tasks";

export type BoardStatus = "inbox" | "active" | "done";

export interface TaskBoardViewProps {
  tasks: TaskDTO[];
  onMove: (task: TaskDTO, status: BoardStatus) => void;
}

const COLUMNS: { status: BoardStatus; labelKey: string }[] = [
  { status: "inbox", labelKey: "tasks.group_inbox" },
  { status: "active", labelKey: "tasks.group_active" },
  { status: "done", labelKey: "tasks.group_done" },
];

/** 看板视图：三列拖拽改状态。 */
export function TaskBoardView({ tasks, onMove }: TaskBoardViewProps) {
  const draggingTaskRef = useRef<TaskDTO | null>(null);

  const visibleTasks = tasks.filter(
    (task) =>
      task.status === "inbox" ||
      task.status === "active" ||
      task.status === "done",
  );

  const handleDragStart = (e: DragEvent, task: TaskDTO) => {
    draggingTaskRef.current = task;
    e.dataTransfer?.setData("text/plain", String(task.id));
    if (e.dataTransfer) e.dataTransfer.effectAllowed = "move";
  };

  const handleDragEnd = () => {
    draggingTaskRef.current = null;
  };

  const handleDrop = (e: DragEvent, status: BoardStatus) => {
    e.preventDefault();
    let task = draggingTaskRef.current;
    if (!task) {
      const rawId = e.dataTransfer?.getData("text/plain");
      if (rawId) {
        task = tasks.find((item) => String(item.id) === rawId) ?? null;
      }
    }
    draggingTaskRef.current = null;
    if (!task || task.status === status) return;
    onMove(task, status);
  };

  return (
    <div
      className="grid grid-cols-1 gap-3 md:grid-cols-3"
      data-testid="task-board-view"
    >
      {COLUMNS.map((column) => {
        const columnTasks = visibleTasks.filter(
          (task) => task.status === column.status,
        );
        return (
          <section
            key={column.status}
            className="my-surface-card flex min-w-0 flex-col gap-2 rounded-xl p-3"
            aria-label={t(column.labelKey)}
            data-testid={`board-column-${column.status}`}
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => handleDrop(e as DragEvent, column.status)}
          >
            <header className="flex items-center justify-between gap-2">
              <h2 className="m-0 text-base font-semibold text-[var(--my-on-surface)]">
                {t(column.labelKey)}
              </h2>
              <span
                className="rounded-full bg-[color-mix(in_oklab,var(--my-outline)_18%,transparent)] px-2 py-0.5 text-xs text-[var(--my-on-surface-variant)]"
                data-testid={`board-count-${column.status}`}
              >
                {columnTasks.length}
              </span>
            </header>

            <ul className="m-0 flex list-none flex-col gap-2 p-0">
              {columnTasks.map((task) => (
                <li
                  key={task.id}
                  draggable
                  data-testid={`board-task-${task.id}`}
                  className="cursor-grab rounded-lg border border-[color-mix(in_oklab,var(--my-outline)_35%,transparent)] bg-[color-mix(in_oklab,var(--my-surface)_88%,transparent)] p-2 active:cursor-grabbing"
                  onDragStart={(e) => handleDragStart(e as DragEvent, task)}
                  onDragEnd={handleDragEnd}
                >
                  <p
                    className={`m-0 break-words text-sm ${
                      task.status === "done"
                        ? "text-[var(--my-on-surface-variant)] line-through"
                        : "text-[var(--my-on-surface)]"
                    }`}
                  >
                    {task.title}
                  </p>
                  {(task.project || (task.tags ?? []).length > 0 || task.due_date) && (
                    <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-[var(--my-on-surface-variant)]">
                      {task.project && (
                        <span className="inline-flex items-center gap-1">
                          <span
                            className="h-2 w-2 rounded-full"
                            style={{ backgroundColor: task.project.color }}
                          />
                          {task.project.name}
                        </span>
                      )}
                      {(task.tags ?? []).map((tag) => (
                        <span key={tag.id}>{tag.name}</span>
                      ))}
                      {task.due_date && (
                        <span>
                          {t("tasks.due_short")}: {task.due_date}
                        </span>
                      )}
                    </div>
                  )}
                </li>
              ))}
            </ul>
          </section>
        );
      })}
    </div>
  );
}
