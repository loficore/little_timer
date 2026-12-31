import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/preact";
import { ApiError, VersionConflictError } from "../utils/apiClient";
import type { TaskDTO } from "../types/tasks";

const mocks = vi.hoisted(() => ({
  client: {
    listTasks: vi.fn(),
    listProjects: vi.fn(),
    listTags: vi.fn(),
    getTask: vi.fn(),
    createTask: vi.fn(),
    updateTask: vi.fn(),
    deleteTask: vi.fn(),
    toggleSubtask: vi.fn(),
    createProject: vi.fn(),
    updateProject: vi.fn(),
    deleteProject: vi.fn(),
    createTag: vi.fn(),
    deleteTag: vi.fn(),
  },
  showToast: vi.fn(),
}));

vi.mock("../utils/apiClientSingleton", () => ({
  getAPIClient: () => mocks.client,
}));

vi.mock("../components/common/Toast", () => ({
  showToast: mocks.showToast,
  ToastContainer: () => null,
}));

vi.mock("../utils/i18n", () => ({
  t: (key: string) => key,
}));

vi.mock("../utils/logger", () => ({
  logError: vi.fn(),
  logSuccess: vi.fn(),
}));

import { TasksPage } from "../TasksPage";

/**
 * 选择下拉项。
 *
 * TasksPage 通过共用 Modal 间接加载了 preact/compat，@testing-library/preact
 * 会把 fireEvent.change 改写成 input 事件；这里直接分发原生 change 事件。
 */
function selectOption(testId: string, value: string) {
  const el = screen.getByTestId(testId) as HTMLSelectElement;
  el.value = value;
  fireEvent(el, new Event("change", { bubbles: true }));
}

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

describe("TasksPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    mocks.client.listTasks.mockReset().mockResolvedValue([
      makeTask({ id: 1, title: "写周报", status: "active" }),
      makeTask({ id: 2, title: "买菜", status: "inbox" }),
    ]);
    mocks.client.listProjects.mockReset().mockResolvedValue([]);
    mocks.client.listTags.mockReset().mockResolvedValue([]);
    mocks.client.getTask.mockReset().mockResolvedValue(makeTask({ id: 1, title: "写周报" }));
    mocks.client.createTask.mockReset().mockResolvedValue(makeTask({ id: 3, title: "新任务" }));
    mocks.client.updateTask
      .mockReset()
      .mockResolvedValue(makeTask({ id: 1, title: "写周报", status: "done" }));
    mocks.client.deleteTask.mockReset().mockResolvedValue(undefined);
  });

  it("渲染任务列表中的任务标题", async () => {
    render(<TasksPage />);

    await waitFor(() => {
      expect(screen.getByText("写周报")).toBeTruthy();
      expect(screen.getByText("买菜")).toBeTruthy();
    });
  });

  it("筛选变化时用新条件重新拉取任务", async () => {
    render(<TasksPage />);

    await waitFor(() => expect(mocks.client.listTasks).toHaveBeenCalled());
    mocks.client.listTasks.mockClear();
    mocks.client.listTasks.mockResolvedValue([
      makeTask({ id: 1, title: "写周报", status: "active" }),
    ]);

    selectOption("task-filter-status", "active");

    await waitFor(() => {
      expect(mocks.client.listTasks).toHaveBeenCalledWith(
        expect.objectContaining({ status: "active" }),
      );
    });
  });

  it("完成任务遇 409 时提示并刷新列表", async () => {
    render(<TasksPage />);

    await waitFor(() => expect(screen.getByText("写周报")).toBeTruthy());
    // 重试一次后仍冲突 → 走 toast + refresh。
    mocks.client.updateTask
      .mockRejectedValueOnce(new VersionConflictError())
      .mockRejectedValueOnce(new VersionConflictError());
    mocks.client.listTasks.mockClear();

    fireEvent.click(screen.getByTestId("task-complete-1"));

    await waitFor(() => {
      expect(mocks.showToast).toHaveBeenCalledWith("tasks.conflict", "error");
    });
    await waitFor(() => {
      expect(mocks.client.listTasks).toHaveBeenCalled();
    });
  });

  it("创建重名项目遇 409 时展示专门提示且不刷新列表", async () => {
    mocks.client.createProject.mockRejectedValueOnce(
      new VersionConflictError("version conflict", "project_name_taken"),
    );
    render(<TasksPage />);

    await waitFor(() => expect(screen.getByText("写周报")).toBeTruthy());
    mocks.client.listProjects.mockClear();
    fireEvent.click(screen.getByTestId("open-project-tag-manager"));
    fireEvent.input(screen.getByTestId("project-create-name"), {
      target: { value: "重复项目" },
    });
    fireEvent.click(screen.getByTestId("project-create-submit"));

    await waitFor(() => {
      expect(mocks.showToast).toHaveBeenCalledWith(
        "tasks.project_name_taken",
        "error",
      );
    });
    expect(mocks.showToast).not.toHaveBeenCalledWith("tasks.conflict", "error");
    expect(mocks.client.listProjects).not.toHaveBeenCalled();
  });

  it("创建重名标签遇 400 tag_name_taken 时展示专门提示", async () => {
    mocks.client.createTag.mockRejectedValueOnce(
      new ApiError(
        'HTTP 400: {"success":false,"error":"tag name taken","code":"tag_name_taken"}',
        400,
        "tag_name_taken",
      ),
    );
    render(<TasksPage />);

    await waitFor(() => expect(screen.getByText("写周报")).toBeTruthy());
    fireEvent.click(screen.getByTestId("open-project-tag-manager"));
    fireEvent.input(screen.getByTestId("tag-create-name"), {
      target: { value: "重复标签" },
    });
    fireEvent.click(screen.getByTestId("tag-create-submit"));

    await waitFor(() => {
      expect(mocks.showToast).toHaveBeenCalledWith(
        "tasks.tag_name_taken",
        "error",
      );
    });
    expect(mocks.showToast).not.toHaveBeenCalledWith(
      expect.stringContaining("HTTP 400"),
      "error",
    );
  });

  it("没有任务时展示空态与引导按钮", async () => {
    mocks.client.listTasks.mockResolvedValue([]);
    render(<TasksPage />);

    await waitFor(() => {
      expect(screen.getByTestId("tasks-empty")).toBeTruthy();
    });
    expect(screen.getByTestId("tasks-empty-cta")).toBeTruthy();
  });

  it("没有任务时切换到日历仍可打开日历视图", async () => {
    mocks.client.listTasks.mockResolvedValue([]);
    render(<TasksPage />);

    await waitFor(() => expect(screen.getByTestId("tasks-empty")).toBeTruthy());
    fireEvent.click(screen.getByTestId("tasks-view-calendar"));

    expect(screen.getByTestId("task-calendar-view")).toBeTruthy();
    expect(screen.queryByTestId("tasks-empty")).toBeNull();
  });

  it("删除任务需要确认：取消不删除，确认后调用 deleteTask", async () => {
    render(<TasksPage />);

    await waitFor(() => expect(screen.getByText("写周报")).toBeTruthy());
    fireEvent.click(screen.getByTestId("task-delete-1"));
    expect(screen.getByTestId("delete-task-confirm-modal")).toBeTruthy();
    expect(mocks.client.deleteTask).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId("delete-task-cancel"));
    expect(screen.queryByTestId("delete-task-confirm-modal")).toBeNull();
    expect(mocks.client.deleteTask).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId("task-delete-1"));
    fireEvent.click(screen.getByTestId("delete-task-confirm"));
    await waitFor(() => {
      expect(mocks.client.deleteTask).toHaveBeenCalledWith(1, 1);
    });
  });

  it("通过快捷输入框创建任务", async () => {
    render(<TasksPage />);

    await waitFor(() => expect(screen.getByText("写周报")).toBeTruthy());
    fireEvent.input(screen.getByTestId("task-new-title"), {
      target: { value: "新任务" },
    });
    fireEvent.submit(screen.getByTestId("task-quick-add"));

    await waitFor(() => {
      expect(mocks.client.createTask).toHaveBeenCalledWith({ title: "新任务" });
    });
  });

  it("视图切换默认列表，切换后保存到 localStorage", async () => {
    render(<TasksPage />);

    await waitFor(() => expect(screen.getByText("写周报")).toBeTruthy());
    expect(screen.getByTestId("task-list-view")).toBeTruthy();

    fireEvent.click(screen.getByTestId("tasks-view-board"));
    expect(screen.getByTestId("task-board-view")).toBeTruthy();
    expect(localStorage.setItem).toHaveBeenCalledWith("tasks_view", "board");

    fireEvent.click(screen.getByTestId("tasks-view-calendar"));
    expect(screen.getByTestId("task-calendar-view")).toBeTruthy();
    expect(localStorage.setItem).toHaveBeenCalledWith("tasks_view", "calendar");
  });

  it("看板拖拽任务调用 updateTask 并在 409 时提示并刷新", async () => {
    render(<TasksPage />);

    await waitFor(() => expect(screen.getByText("写周报")).toBeTruthy());
    fireEvent.click(screen.getByTestId("tasks-view-board"));

    const card = screen.getByTestId("board-task-1");
    const doneCol = screen.getByTestId("board-column-done");
    const store: Record<string, string> = {};
    const dt = {
      setData: (k: string, v: string) => {
        store[k] = v;
      },
      getData: (k: string) => store[k] ?? "",
      effectAllowed: "move",
      dropEffect: "move",
    };

    fireEvent.dragStart(card, { dataTransfer: dt });
    fireEvent.drop(doneCol, { dataTransfer: dt });

    await waitFor(() => {
      expect(mocks.client.updateTask).toHaveBeenCalledWith(1, {
        status: "done",
        version: 1,
      });
    });

    await waitFor(() => expect(mocks.client.listTasks).toHaveBeenCalled());
    // 重试一次后仍冲突 → 走 toast + refresh。
    mocks.client.updateTask
      .mockRejectedValueOnce(new VersionConflictError())
      .mockRejectedValueOnce(new VersionConflictError());
    mocks.client.listTasks.mockClear();
    fireEvent.dragStart(screen.getByTestId("board-task-1"), { dataTransfer: dt });
    fireEvent.drop(screen.getByTestId("board-column-done"), { dataTransfer: dt });

    await waitFor(() => {
      expect(mocks.showToast).toHaveBeenCalledWith("tasks.conflict", "error");
    });
    await waitFor(() => {
      expect(mocks.client.listTasks).toHaveBeenCalled();
    });
  });

  it("点击导入/导出入口打开弹窗", async () => {
    render(<TasksPage />);

    await waitFor(() => expect(screen.getByText("写周报")).toBeTruthy());
    fireEvent.click(screen.getByTestId("tasks-open-import-export"));

    expect(screen.getByTestId("import-export-dialog")).toBeTruthy();
  });

  it("日历点击空白日期后新建的任务带上 due_date", async () => {
    render(<TasksPage />);

    await waitFor(() => expect(screen.getByText("写周报")).toBeTruthy());
    fireEvent.click(screen.getByTestId("tasks-view-calendar"));

    const cell = screen.getAllByTestId(/^calendar-day-/)[0];
    const date = cell.getAttribute("data-date") as string;
    fireEvent.click(cell);

    fireEvent.input(screen.getByTestId("task-new-title"), {
      target: { value: "日历任务" },
    });
    fireEvent.submit(screen.getByTestId("task-quick-add"));

    await waitFor(() => {
      expect(mocks.client.createTask).toHaveBeenCalledWith({
        title: "日历任务",
        due_date: date,
      });
    });
  });
});
