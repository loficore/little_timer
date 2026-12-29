/**
 * TaskCalendarView —— 待办月历视图。
 *
 * 6×7 固定网格（周一起始）；`scheduled_start/end` 按本地时区渲染为
 * 开始日的时间块（跨天任务只显示在开始日），`due_date` 显示截止标记；
 * 点击日期格空白处触发新建，点击任务块触发编辑。
 */

import { useState } from "preact/hooks";
import { t } from "../../utils/i18n";
import { monthGrid, toDateString } from "../../utils/dateGrid";
import {
  ChevronLeftIconComponent,
  ChevronRightIconComponent,
} from "../../utils/icons";
import type { TaskDTO } from "../../types/tasks";

export interface TaskCalendarViewProps {
  tasks: TaskDTO[];
  /** 点击日期格空白处，回传 `YYYY-MM-DD`。 */
  onCreateOn: (dateStr: string) => void;
  /** 点击已有任务块 / 截止标记。 */
  onEdit: (task: TaskDTO) => void;
  /** 初始显示月份（测试用；缺省为当前月）。 */
  initialMonth?: { year: number; month: number };
}

const WEEKDAYS = [
  "tasks.weekday_mon",
  "tasks.weekday_tue",
  "tasks.weekday_wed",
  "tasks.weekday_thu",
  "tasks.weekday_fri",
  "tasks.weekday_sat",
  "tasks.weekday_sun",
];

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

/** unix 秒 → 本地 HH:mm。 */
function formatTime(sec: number): string {
  const d = new Date(sec * 1000);
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

/** 待办日历视图：月视图网格 + 时间块 / 截止标记。 */
export function TaskCalendarView({
  tasks,
  onCreateOn,
  onEdit,
  initialMonth,
}: TaskCalendarViewProps) {
  const [cursor, setCursor] = useState(() => {
    if (initialMonth) {
      return new Date(initialMonth.year, initialMonth.month - 1, 1);
    }
    const now = new Date();
    return new Date(now.getFullYear(), now.getMonth(), 1);
  });

  const year = cursor.getFullYear();
  const month = cursor.getMonth() + 1;
  const grid = monthGrid(year, month);
  const monthPrefix = `${year}-${pad2(month)}`;

  const scheduledByDate = new Map<string, TaskDTO[]>();
  const dueByDate = new Map<string, TaskDTO[]>();
  for (const task of tasks) {
    if (typeof task.scheduled_start === "number") {
      const dateStr = toDateString(new Date(task.scheduled_start * 1000));
      const list = scheduledByDate.get(dateStr) ?? [];
      list.push(task);
      scheduledByDate.set(dateStr, list);
    }
    if (task.due_date) {
      const list = dueByDate.get(task.due_date) ?? [];
      list.push(task);
      dueByDate.set(task.due_date, list);
    }
  }

  const shiftMonth = (delta: number) => {
    setCursor((prev) => new Date(prev.getFullYear(), prev.getMonth() + delta, 1));
  };

  return (
    <div className="space-y-3" data-testid="task-calendar-view">
      <div className="flex items-center justify-between gap-2">
        <button
          type="button"
          className="btn btn-ghost btn-sm btn-circle"
          aria-label={t("tasks.calendar_prev_month")}
          data-testid="calendar-prev-month"
          onClick={() => shiftMonth(-1)}
        >
          <ChevronLeftIconComponent className="h-4 w-4" />
        </button>
        <h2
          className="m-0 text-base font-semibold text-[var(--my-on-surface)]"
          data-testid="calendar-month-title"
        >
          {t("tasks.calendar_month_title", { year, month })}
        </h2>
        <button
          type="button"
          className="btn btn-ghost btn-sm btn-circle"
          aria-label={t("tasks.calendar_next_month")}
          data-testid="calendar-next-month"
          onClick={() => shiftMonth(1)}
        >
          <ChevronRightIconComponent className="h-4 w-4" />
        </button>
      </div>

      <div className="my-surface-card rounded-xl p-2 sm:p-3">
        <div className="grid grid-cols-7 gap-1" aria-hidden="true">
          {WEEKDAYS.map((key) => (
            <div
              key={key}
              className="px-1 py-1 text-center text-xs font-medium text-[var(--my-on-surface-variant)]"
            >
              {t(key)}
            </div>
          ))}
        </div>

        <div className="mt-1 grid grid-cols-7 gap-1">
          {grid.map((dateStr) => {
            const inMonth = dateStr.startsWith(monthPrefix);
            const dayTasks = scheduledByDate.get(dateStr) ?? [];
            const dueTasks = dueByDate.get(dateStr) ?? [];
            const dayNumber = Number(dateStr.slice(8));
            return (
              // 日期格：点击空白处新建任务
              <div
                key={dateStr}
                role="gridcell"
                tabIndex={0}
                data-testid={`calendar-day-${dateStr}`}
                data-date={dateStr}
                className={`min-h-[5.5rem] min-w-0 cursor-pointer rounded-lg border border-[color-mix(in_oklab,var(--my-outline)_25%,transparent)] p-1 transition-colors hover:border-[var(--my-primary)] ${
                  inMonth
                    ? "bg-[color-mix(in_oklab,var(--my-surface)_92%,transparent)]"
                    : "opacity-50"
                }`}
                onClick={() => onCreateOn(dateStr)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && e.target === e.currentTarget) {
                    onCreateOn(dateStr);
                  }
                }}
              >
                <div className="mb-1 text-right text-xs text-[var(--my-on-surface-variant)]">
                  {dayNumber}
                </div>
                <div className="flex min-w-0 flex-col gap-1">
                  {dayTasks.map((task) => (
                    <button
                      key={`scheduled-${task.id}`}
                      type="button"
                      className="block w-full min-w-0 truncate rounded px-1 py-0.5 text-left text-xs text-[var(--my-on-surface)]"
                      style={{
                        backgroundColor:
                          "color-mix(in oklab, var(--my-primary) 18%, transparent)",
                      }}
                      data-testid={`calendar-task-${task.id}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        onEdit(task);
                      }}
                    >
                      {typeof task.scheduled_start === "number"
                        ? `${formatTime(task.scheduled_start)} `
                        : ""}
                      {task.title}
                    </button>
                  ))}
                  {dueTasks.map((task) => (
                    <button
                      key={`due-${task.id}`}
                      type="button"
                      className="block w-full min-w-0 truncate rounded border border-dashed border-[var(--my-primary)] px-1 py-0.5 text-left text-[11px] text-[var(--my-on-surface-variant)]"
                      data-testid={`calendar-due-${task.id}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        onEdit(task);
                      }}
                    >
                      {t("tasks.due_short")}: {task.title}
                    </button>
                  ))}
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
