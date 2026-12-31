import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent, within } from "@testing-library/preact";

vi.mock("../../../utils/i18n", () => ({
  t: (key: string) => key,
}));

import { TaskBoardView } from "../../../components/Tasks/TaskBoardView";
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

const tasks = [
  makeTask({ id: 1, title: "收集任务", status: "inbox" }),
  makeTask({ id: 2, title: "待办一", status: "active" }),
  makeTask({ id: 3, title: "待办二", status: "active" }),
  makeTask({ id: 4, title: "已完成任务", status: "done" }),
  makeTask({ id: 5, title: "归档任务", status: "archived" }),
];

function makeDataTransfer() {
  const store: Record<string, string> = {};
  return {
    store,
    dropEffect: "move",
    effectAllowed: "move",
    setData: vi.fn((key: string, value: string) => {
      store[key] = value;
    }),
    getData: vi.fn((key: string) => store[key] ?? ""),
  };
}

describe("TaskBoardView", () => {
  it("三列计数正确且不显示归档任务", () => {
    render(<TaskBoardView tasks={tasks} onMove={vi.fn()} />);

    expect(
      within(screen.getByTestId("board-column-inbox")).getAllByTestId(/^board-task-/),
    ).toHaveLength(1);
    expect(
      within(screen.getByTestId("board-column-active")).getAllByTestId(/^board-task-/),
    ).toHaveLength(2);
    expect(
      within(screen.getByTestId("board-column-done")).getAllByTestId(/^board-task-/),
    ).toHaveLength(1);
    expect(screen.queryByText("归档任务")).toBeNull();
  });

  it("拖拽任务到已完成列调用 onMove(task, done)", () => {
    const onMove = vi.fn();
    render(<TaskBoardView tasks={tasks} onMove={onMove} />);

    const card = screen.getByTestId("board-task-2");
    const doneCol = screen.getByTestId("board-column-done");
    const dt = makeDataTransfer();

    fireEvent.dragStart(card, { dataTransfer: dt });
    fireEvent.dragOver(doneCol, { dataTransfer: dt });
    fireEvent.drop(doneCol, { dataTransfer: dt });

    expect(onMove).toHaveBeenCalledWith(tasks[1], "done");
  });

  it("拖回收集箱调用 onMove(task, inbox)", () => {
    const onMove = vi.fn();
    render(<TaskBoardView tasks={tasks} onMove={onMove} />);

    const card = screen.getByTestId("board-task-4");
    const inboxCol = screen.getByTestId("board-column-inbox");
    const dt = makeDataTransfer();

    fireEvent.dragStart(card, { dataTransfer: dt });
    fireEvent.drop(inboxCol, { dataTransfer: dt });

    expect(onMove).toHaveBeenCalledWith(tasks[3], "inbox");
  });
});
