import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/preact";
import { VersionConflictError } from "../../../utils/apiClient";
import type { TaskDTO } from "../../../types/tasks";

const mocks = vi.hoisted(() => ({
  client: {
    listTasks: vi.fn(),
    getTask: vi.fn(),
    updateTask: vi.fn(),
    createSubtask: vi.fn(),
    updateSubtask: vi.fn(),
    deleteSubtask: vi.fn(),
  },
}));

vi.mock("../../../utils/apiClientSingleton", () => ({
  getAPIClient: () => mocks.client,
}));

vi.mock("../../../utils/i18n", () => ({
  t: (key: string, params?: Record<string, unknown>) => {
    let out = key;
    if (params) {
      for (const [k, v] of Object.entries(params)) {
        out = out.replace(`{${k}}`, String(v));
      }
    }
    return out;
  },
}));

import { TaskEditModal } from "../../../components/Tasks/TaskEditModal";

/** 选择下拉项（TaskEditModal 经 Modal 加载 preact/compat，见 TasksPage.test 说明）。 */
function selectOption(testId: string, value: string) {
  const el = screen.getByTestId(testId) as HTMLSelectElement;
  el.value = value;
  fireEvent(el, new Event("change", { bubbles: true }));
}

const task: TaskDTO = {
  id: 5,
  title: "旧标题",
  notes: "",
  status: "active",
  pinned: false,
  estimated_minutes: 30,
  order_index: 0,
  source: "manual",
  version: 7,
  priority_score: 3,
  urgency_score: 4,
  energy_required: 2,
  context_tag: "写作",
  blocked_by: [],
  tags: [],
  subtasks: [],
  recurrence_rule: "",
  created_at: "2026-12-29T00:00:00Z",
  updated_at: "2026-12-29T00:00:00Z",
};

describe("TaskEditModal", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.client.listTasks.mockReset().mockResolvedValue([]);
    mocks.client.getTask.mockReset().mockResolvedValue(task);
    mocks.client.updateTask
      .mockReset()
      .mockResolvedValue({ ...task, title: "新标题", version: 8 });
  });

  it("保存标题、标签与重复预设时调用 updateTask 并带上 version", async () => {
    const onSaved = vi.fn();
    const onClose = vi.fn();
    render(
      <TaskEditModal
        task={task}
        projects={[]}
        tags={[]}
        onClose={onClose}
        onSaved={onSaved}
      />,
    );

    fireEvent.input(screen.getByTestId("task-edit-title"), {
      target: { value: "新标题" },
    });
    fireEvent.input(screen.getByTestId("task-edit-tags"), {
      target: { value: "work" },
    });
    selectOption("recurrence-preset", "daily");
    fireEvent.click(screen.getByTestId("task-edit-save"));

    await waitFor(() => {
      expect(mocks.client.updateTask).toHaveBeenCalledTimes(1);
    });
    expect(mocks.client.updateTask).toHaveBeenCalledWith(5, {
      version: 7,
      title: "新标题",
      tags: ["work"],
      recurrence_rule: "FREQ=DAILY;INTERVAL=1",
    });
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    expect(onSaved).toHaveBeenCalled();
  });

  it("保存遇 409 时展示冲突提示并重新拉取最新任务", async () => {
    const onSaved = vi.fn();
    const onClose = vi.fn();
    mocks.client.updateTask.mockRejectedValue(new VersionConflictError());
    mocks.client.getTask.mockResolvedValue({
      ...task,
      title: "远端标题",
      version: 9,
    });

    render(
      <TaskEditModal
        task={task}
        projects={[]}
        tags={[]}
        onClose={onClose}
        onSaved={onSaved}
      />,
    );

    fireEvent.input(screen.getByTestId("task-edit-title"), {
      target: { value: "本地标题" },
    });
    fireEvent.click(screen.getByTestId("task-edit-save"));

    await waitFor(() => {
      expect(screen.getByTestId("conflict-banner")).toBeTruthy();
    });
    expect(mocks.client.getTask).toHaveBeenCalledWith(5);
    expect(onSaved).toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
    await waitFor(() => {
      expect(
        (screen.getByTestId("task-edit-title") as HTMLInputElement).value,
      ).toBe("远端标题");
    });
  });
});
