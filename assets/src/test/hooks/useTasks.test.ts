import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook } from "@testing-library/preact";
import { useTasks } from "../../hooks/useTasks";
import { ApiError, VersionConflictError } from "../../utils/apiClient";
import type { TaskDTO } from "../../types/tasks";

const { showToastMock, mockApiClient } = vi.hoisted(() => ({
  showToastMock: vi.fn(),
  mockApiClient: {
    listTasks: vi.fn(),
    listProjects: vi.fn(),
    listTags: vi.fn(),
    getTask: vi.fn(),
    createTask: vi.fn(),
    updateTask: vi.fn(),
    deleteTask: vi.fn(),
    createProject: vi.fn(),
    updateProject: vi.fn(),
    deleteProject: vi.fn(),
    createTag: vi.fn(),
    deleteTag: vi.fn(),
  },
}));

vi.mock("../../utils/apiClientSingleton", () => ({
  getAPIClient: vi.fn(() => mockApiClient),
}));

vi.mock("../../components/common/Toast", () => ({
  showToast: showToastMock,
}));

vi.mock("../../utils/i18n", () => ({
  t: (key: string) => key,
}));

vi.mock("../../utils/logger", () => ({
  logError: vi.fn(),
}));

const makeTask = (overrides: Partial<TaskDTO> = {}): TaskDTO =>
  ({
    id: 1,
    title: "任务",
    status: "active",
    pinned: false,
    estimated_minutes: 0,
    order_index: 0,
    source: "user",
    version: 3,
    priority_score: 0,
    urgency_score: 0,
    energy_required: 0,
    context_tag: "",
    created_at: "",
    updated_at: "",
    ...overrides,
  }) as TaskDTO;

describe("useTasks Hook - 409 有界重试", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockApiClient.listTasks.mockResolvedValue([]);
    mockApiClient.listProjects.mockResolvedValue([]);
    mockApiClient.listTags.mockResolvedValue([]);
    mockApiClient.getTask.mockResolvedValue(makeTask({ version: 9 }));
    mockApiClient.updateTask.mockResolvedValue(makeTask({ version: 10 }));
    mockApiClient.deleteTask.mockResolvedValue(undefined);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("updateTask 遇到 409 后拉最新 version 重发一次并成功", async () => {
    mockApiClient.updateTask
      .mockRejectedValueOnce(new VersionConflictError("version conflict", "version_conflict"))
      .mockResolvedValueOnce(makeTask({ version: 9 }));
    mockApiClient.getTask.mockResolvedValueOnce(makeTask({ version: 9 }));

    const { result } = renderHook(() => useTasks());

    await result.current.updateTask(1, { version: 3, title: "改标题" });

    expect(mockApiClient.getTask).toHaveBeenCalledWith(1);
    expect(mockApiClient.updateTask).toHaveBeenCalledTimes(2);
    expect(mockApiClient.updateTask.mock.calls[0]).toEqual([
      1,
      { version: 3, title: "改标题" },
    ]);
    expect(mockApiClient.updateTask.mock.calls[1]).toEqual([
      1,
      { version: 9, title: "改标题" },
    ]);
    expect(showToastMock).not.toHaveBeenCalledWith("tasks.conflict", "error");
  });

  it("updateTask 连续两次 409 时 toast 冲突并刷新", async () => {
    mockApiClient.updateTask
      .mockRejectedValueOnce(new VersionConflictError("version conflict", "version_conflict"))
      .mockRejectedValueOnce(new VersionConflictError("version conflict", "version_conflict"));
    mockApiClient.getTask.mockResolvedValueOnce(makeTask({ version: 9 }));

    const { result } = renderHook(() => useTasks());
    await vi.waitFor(() => expect(mockApiClient.listTasks).toHaveBeenCalledTimes(1));

    await result.current.updateTask(1, { version: 3, title: "改标题" });

    expect(mockApiClient.updateTask).toHaveBeenCalledTimes(2);
    expect(showToastMock).toHaveBeenCalledWith("tasks.conflict", "error");
    expect(mockApiClient.listTasks).toHaveBeenCalledTimes(2);
  });

  it("updateTask 遇到 task_blocked 409 不重试", async () => {
    mockApiClient.updateTask.mockRejectedValueOnce(
      new VersionConflictError("blocked", "task_blocked"),
    );

    const { result } = renderHook(() => useTasks());

    await result.current.updateTask(1, { version: 3, title: "改标题" });

    expect(mockApiClient.updateTask).toHaveBeenCalledTimes(1);
    expect(mockApiClient.getTask).not.toHaveBeenCalled();
    expect(showToastMock).toHaveBeenCalledWith("tasks.blocked", "error");
  });

  it("completeTask 409 后重试仍使用同一目标 status", async () => {
    mockApiClient.updateTask
      .mockRejectedValueOnce(new VersionConflictError("version conflict", "version_conflict"))
      .mockResolvedValueOnce(makeTask({ status: "done", version: 5 }));
    mockApiClient.getTask.mockResolvedValueOnce(makeTask({ status: "active", version: 4 }));

    const { result } = renderHook(() => useTasks());
    const task = makeTask({ id: 2, status: "active", version: 3 });

    await result.current.completeTask(task);

    expect(mockApiClient.updateTask).toHaveBeenCalledTimes(2);
    expect(mockApiClient.updateTask.mock.calls[0]).toEqual([
      2,
      { version: 3, status: "done" },
    ]);
    expect(mockApiClient.updateTask.mock.calls[1]).toEqual([
      2,
      { version: 4, status: "done" },
    ]);
  });

  it("deleteTask 409 后拉最新 version 重发成功", async () => {
    mockApiClient.deleteTask
      .mockRejectedValueOnce(new VersionConflictError("version conflict", "version_conflict"))
      .mockResolvedValueOnce(undefined);
    mockApiClient.getTask.mockResolvedValueOnce(makeTask({ version: 6 }));

    const { result } = renderHook(() => useTasks());
    const task = makeTask({ id: 1, version: 3 });

    await result.current.deleteTask(task);

    expect(mockApiClient.getTask).toHaveBeenCalledWith(1);
    expect(mockApiClient.deleteTask).toHaveBeenCalledTimes(2);
    expect(mockApiClient.deleteTask.mock.calls[0]).toEqual([1, 3]);
    expect(mockApiClient.deleteTask.mock.calls[1]).toEqual([1, 6]);
    expect(showToastMock).not.toHaveBeenCalled();
  });

  it("deleteTask 409 且 getTask 404 时视为成功不报错", async () => {
    mockApiClient.deleteTask.mockRejectedValueOnce(
      new VersionConflictError("version conflict", "version_conflict"),
    );
    mockApiClient.getTask.mockRejectedValueOnce(new ApiError("HTTP 404: not found", 404));

    const { result } = renderHook(() => useTasks());
    await vi.waitFor(() => expect(mockApiClient.listTasks).toHaveBeenCalledTimes(1));
    const task = makeTask({ id: 1, version: 3 });

    await result.current.deleteTask(task);

    expect(mockApiClient.deleteTask).toHaveBeenCalledTimes(1);
    expect(showToastMock).not.toHaveBeenCalled();
    expect(mockApiClient.listTasks).toHaveBeenCalledTimes(2);
  });
});
