import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent, within } from "@testing-library/preact";

vi.mock("../../../utils/i18n", () => ({
  t: (key: string) => key,
}));

import { TaskCalendarView } from "../../../components/Tasks/TaskCalendarView";
import type { TaskDTO } from "../../../types/tasks";

function makeTask(overrides: Partial<TaskDTO> & { id: number; title: string }): TaskDTO {
  const { id, title, ...rest } = overrides;
  return {
    id,
    title,
    status: "active",
    pinned: false,
    estimated_minutes: 30,
    order_index: 0,
    source: "manual",
    version: 1,
    priority_score: 3,
    urgency_score: 4,
    energy_required: 2,
    context_tag: "写作",
    created_at: "2026-12-29T00:00:00Z",
    updated_at: "2026-12-29T00:00:00Z",
    tags: [],
    subtasks: [],
    ...rest,
  };
}

/** 构造本地时区的 unix 秒。 */
function localUnix(
  year: number,
  month: number,
  day: number,
  hour = 9,
  minute = 0,
): number {
  return Math.floor(new Date(year, month - 1, day, hour, minute).getTime() / 1000);
}

const DEC_2026 = { year: 2026, month: 12 };

describe("TaskCalendarView", () => {
  it("固定日期任务出现在对应日期格", () => {
    const task = makeTask({
      id: 1,
      title: "固定日程",
      scheduled_start: localUnix(2026, 12, 10, 9),
      scheduled_end: localUnix(2026, 12, 10, 11),
    });
    render(
      <TaskCalendarView
        tasks={[task]}
        onCreateOn={vi.fn()}
        onEdit={vi.fn()}
        initialMonth={DEC_2026}
      />,
    );

    expect(screen.getAllByTestId(/^calendar-day-/)).toHaveLength(42);
    const cell = screen.getByTestId("calendar-day-2026-12-10");
    expect(within(cell).getByText(/固定日程/)).toBeTruthy();
  });

  it("点击空白日期格触发 onCreateOn(YYYY-MM-DD)", () => {
    const onCreateOn = vi.fn();
    render(
      <TaskCalendarView
        tasks={[]}
        onCreateOn={onCreateOn}
        onEdit={vi.fn()}
        initialMonth={DEC_2026}
      />,
    );

    fireEvent.click(screen.getByTestId("calendar-day-2026-12-31"));
    expect(onCreateOn).toHaveBeenCalledWith("2026-12-31");
  });

  it("跨天任务只在开始日渲染一次", () => {
    const task = makeTask({
      id: 2,
      title: "跨天任务",
      scheduled_start: localUnix(2026, 12, 12, 22),
      scheduled_end: localUnix(2026, 12, 14, 2),
    });
    render(
      <TaskCalendarView
        tasks={[task]}
        onCreateOn={vi.fn()}
        onEdit={vi.fn()}
        initialMonth={DEC_2026}
      />,
    );

    expect(
      within(screen.getByTestId("calendar-day-2026-12-12")).getByText(/跨天任务/),
    ).toBeTruthy();
    expect(
      within(screen.getByTestId("calendar-day-2026-12-13")).queryByText(/跨天任务/),
    ).toBeNull();
    expect(
      within(screen.getByTestId("calendar-day-2026-12-14")).queryByText(/跨天任务/),
    ).toBeNull();
    expect(screen.getAllByText(/跨天任务/)).toHaveLength(1);
  });

  it("due_date 在对应日期格显示截止标记", () => {
    const task = makeTask({ id: 3, title: "有截止", due_date: "2026-12-20" });
    render(
      <TaskCalendarView
        tasks={[task]}
        onCreateOn={vi.fn()}
        onEdit={vi.fn()}
        initialMonth={DEC_2026}
      />,
    );

    const cell = screen.getByTestId("calendar-day-2026-12-20");
    expect(within(cell).getByTestId("calendar-due-3")).toBeTruthy();
  });

  it("点击任务块打开编辑弹窗且不触发新建", () => {
    const onCreateOn = vi.fn();
    const onEdit = vi.fn();
    const task = makeTask({
      id: 4,
      title: "编辑我",
      scheduled_start: localUnix(2026, 12, 15, 9),
      scheduled_end: localUnix(2026, 12, 15, 10),
    });
    render(
      <TaskCalendarView
        tasks={[task]}
        onCreateOn={onCreateOn}
        onEdit={onEdit}
        initialMonth={DEC_2026}
      />,
    );

    fireEvent.click(screen.getByTestId("calendar-task-4"));
    expect(onEdit).toHaveBeenCalledWith(task);
    expect(onCreateOn).not.toHaveBeenCalled();
  });

  it("可切换到上个月与下个月", () => {
    render(
      <TaskCalendarView
        tasks={[]}
        onCreateOn={vi.fn()}
        onEdit={vi.fn()}
        initialMonth={DEC_2026}
      />,
    );

    fireEvent.click(screen.getByTestId("calendar-next-month"));
    expect(screen.getByTestId("calendar-day-2027-01-01")).toBeTruthy();
    fireEvent.click(screen.getByTestId("calendar-prev-month"));
    fireEvent.click(screen.getByTestId("calendar-prev-month"));
    expect(screen.getByTestId("calendar-day-2026-11-30")).toBeTruthy();
  });
});
