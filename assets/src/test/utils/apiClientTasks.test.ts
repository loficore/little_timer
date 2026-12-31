/**
 * 待办域 API 客户端契约测试。
 *
 * 覆盖：任务筛选 / 创建 / 更新、项目、标签、导入导出、统计，
 * 以及 startTimer 透传 task_id。
 *
 * 全程 mock global.fetch，只断言"发出去的请求"与"解析回来的结果"，
 * 不依赖任何真实后端。
 */
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { APIClient, ApiError, VersionConflictError } from "../../utils/apiClient";

const mockFetch = vi.fn();

global.fetch = mockFetch;

const BASE = "http://localhost:8080";

describe("APIClient 待办域", () => {
  let client: APIClient;

  beforeEach(() => {
    vi.clearAllMocks();
    client = new APIClient(BASE);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  /** 最近一次 fetch 调用的 URL（字符串化）。 */
  const lastUrl = (): string => String(mockFetch.mock.calls[mockFetch.mock.calls.length - 1][0]);
  /** 最近一次 fetch 调用的 init。 */
  const lastInit = (): RequestInit =>
    mockFetch.mock.calls[mockFetch.mock.calls.length - 1][1] as RequestInit;
  /** 最近一次 fetch 调用的请求体（JSON 解析后）。 */
  const lastBody = (): Record<string, unknown> => JSON.parse(String(lastInit().body));
  /** 最近一次 fetch 调用的请求头。 */
  const lastHeaders = (): Record<string, string> =>
    (lastInit().headers ?? {}) as Record<string, string>;
  /** 最近一次请求的 query 参数。 */
  const lastQuery = (): URLSearchParams => new URL(lastUrl()).searchParams;

  describe("listTasks", () => {
    it("应该把筛选条件放进 query", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => [] });

      await client.listTasks({ project_id: 1, tag: "work", q: "周报" });

      expect(new URL(lastUrl()).pathname).toBe("/api/tasks");
      expect(lastQuery().get("project_id")).toBe("1");
      expect(lastQuery().get("tag")).toBe("work");
      expect(lastQuery().get("q")).toBe("周报");
    });

    it("不带筛选条件时不应带 query", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => [] });

      await client.listTasks();

      expect(lastUrl()).toBe(`${BASE}/api/tasks`);
    });

    it("应该透传状态、布尔与分页参数", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => [] });

      await client.listTasks({
        status: "active",
        due_from: "2026-12-01",
        due_to: "2026-12-31",
        scheduled_from: 100,
        scheduled_to: 200,
        blocked: true,
        include_archived: false,
        limit: 20,
        offset: 40,
      });

      const q = lastQuery();
      expect(q.get("status")).toBe("active");
      expect(q.get("due_from")).toBe("2026-12-01");
      expect(q.get("due_to")).toBe("2026-12-31");
      expect(q.get("scheduled_from")).toBe("100");
      expect(q.get("scheduled_to")).toBe("200");
      expect(q.get("blocked")).toBe("true");
      expect(q.get("include_archived")).toBe("false");
      expect(q.get("limit")).toBe("20");
      expect(q.get("offset")).toBe("40");
    });

    it("应该返回后端给出的任务列表", async () => {
      const tasks = [{ id: 1, title: "写周报", version: 3 }];
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => tasks });

      await expect(client.listTasks()).resolves.toEqual(tasks);
    });

    it("应该透传 parent_id", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => [] });

      await client.listTasks({ parent_id: 9 });

      expect(lastQuery().get("parent_id")).toBe("9");
    });
  });

  describe("409 冲突映射", () => {
    const conflictResponse = () => ({
      ok: false,
      status: 409,
      text: async () => '{"code":"version_conflict"}',
    });

    it("updateTask 的 409 抛 VersionConflictError", async () => {
      mockFetch.mockResolvedValueOnce(conflictResponse());

      await expect(
        client.updateTask(5, { version: 1, title: "写周报" }),
      ).rejects.toBeInstanceOf(VersionConflictError);
    });

    it("updateProject 的 409 抛 VersionConflictError", async () => {
      mockFetch.mockResolvedValueOnce(conflictResponse());

      await expect(
        client.updateProject(2, { name: "改名" }, 4),
      ).rejects.toBeInstanceOf(VersionConflictError);
    });

    it("deleteProject 的 409 抛 VersionConflictError", async () => {
      mockFetch.mockResolvedValueOnce(conflictResponse());

      await expect(client.deleteProject(2, 4)).rejects.toBeInstanceOf(
        VersionConflictError,
      );
    });

    it("deleteTag 的 409 抛 VersionConflictError", async () => {
      mockFetch.mockResolvedValueOnce(conflictResponse());

      await expect(client.deleteTag(3, 2)).rejects.toBeInstanceOf(
        VersionConflictError,
      );
    });

    it("createProject 的 409 保留 project_name_taken code", async () => {
      mockFetch.mockResolvedValueOnce({
        ok: false,
        status: 409,
        text: async () => '{"code":"project_name_taken"}',
      });

      const err = await client
        .createProject({ name: "重复" })
        .then(() => null, (e: unknown) => e);

      expect(err).toBeInstanceOf(VersionConflictError);
      expect((err as VersionConflictError).code).toBe("project_name_taken");
    });
  });

  describe("400 业务错误映射", () => {
    it("createTag 的 400 抛 ApiError 并保留 tag_name_taken code", async () => {
      mockFetch.mockResolvedValueOnce({
        ok: false,
        status: 400,
        text: async () => '{"code":"tag_name_taken"}',
      });

      const err = await client
        .createTag({ name: "重复" })
        .then(() => null, (e: unknown) => e);

      expect(err).toBeInstanceOf(ApiError);
      expect((err as ApiError).code).toBe("tag_name_taken");
      expect((err as ApiError).status).toBe(400);
    });
  });

  describe("createTask", () => {
    it("应该用 input 作为请求体并带上版本闸门", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ id: 9, version: 1 }) });

      await client.createTask({
        title: "写周报",
        notes: "整理本周进展",
        project_id: 3,
        tags: ["work"],
        due_date: "2026-12-31",
      });

      expect(new URL(lastUrl()).pathname).toBe("/api/tasks");
      expect(lastInit().method).toBe("POST");
      expect(lastHeaders()["If-Match"]).toBe('"0"');
      const body = lastBody();
      expect(body.title).toBe("写周报");
      expect(body.notes).toBe("整理本周进展");
      expect(body.project_id).toBe(3);
      expect(body.tags).toEqual(["work"]);
      expect(body.due_date).toBe("2026-12-31");
      expect(body.version).toBe(0);
    });
  });

  describe("updateTask", () => {
    it("PATCH 请求体应带 version 并设置 If-Match", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ id: 5, version: 8 }) });

      await client.updateTask(5, {
        version: 7,
        title: "写周报",
        tags: ["work"],
        recurrence_rule: "FREQ=DAILY;INTERVAL=1",
      });

      expect(new URL(lastUrl()).pathname).toBe("/api/tasks/5");
      expect(lastInit().method).toBe("PATCH");
      expect(lastHeaders()["If-Match"]).toBe('"7"');
      const body = lastBody();
      expect(body.version).toBe(7);
      expect(body.title).toBe("写周报");
      expect(body.tags).toEqual(["work"]);
      expect(body.recurrence_rule).toBe("FREQ=DAILY;INTERVAL=1");
    });

    it("应保留只改排期时间的既有用法", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ id: 5, version: 8 }) });

      await client.updateTask(5, { version: 7, scheduled_start: 100, scheduled_end: 200 });

      const body = lastBody();
      expect(body.version).toBe(7);
      expect(body.scheduled_start).toBe(100);
      expect(body.scheduled_end).toBe(200);
    });
  });

  describe("deleteTask", () => {
    it("204 No Content 不应被当成失败（不解析空 body）", async () => {
      mockFetch.mockResolvedValueOnce({
        ok: true,
        status: 204,
        json: async () => {
          throw new SyntaxError("Unexpected end of JSON input");
        },
      });

      await expect(client.deleteTask(1, 3)).resolves.toBeUndefined();
    });
  });

  describe("项目", () => {
    it("listProjects 应该带 include_archived", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => [{ id: 1, name: "工作" }] });

      const projects = await client.listProjects(true);

      expect(new URL(lastUrl()).pathname).toBe("/api/projects");
      expect(lastQuery().get("include_archived")).toBe("true");
      expect(projects).toEqual([{ id: 1, name: "工作" }]);
    });

    it("createProject 应该 POST name/color/order_index", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ id: 2, name: "工作" }) });

      await client.createProject({ name: "工作", color: "#ff0000", order_index: 3 });

      expect(new URL(lastUrl()).pathname).toBe("/api/projects");
      expect(lastInit().method).toBe("POST");
      expect(lastHeaders()["If-Match"]).toBe('"0"');
      const body = lastBody();
      expect(body.name).toBe("工作");
      expect(body.color).toBe("#ff0000");
      expect(body.order_index).toBe(3);
    });

    it("updateProject 应该 PATCH 并带版本", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ id: 2, name: "改名" }) });

      await client.updateProject(2, { name: "改名", archived: true }, 4);

      expect(new URL(lastUrl()).pathname).toBe("/api/projects/2");
      expect(lastInit().method).toBe("PATCH");
      expect(lastHeaders()["If-Match"]).toBe('"4"');
      const body = lastBody();
      expect(body.name).toBe("改名");
      expect(body.archived).toBe(true);
    });

    it("deleteProject 应该 DELETE 并带版本", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, status: 200, text: async () => "" });

      await client.deleteProject(2, 4);

      expect(new URL(lastUrl()).pathname).toBe("/api/projects/2");
      expect(lastInit().method).toBe("DELETE");
      expect(lastHeaders()["If-Match"]).toBe('"4"');
    });
  });

  describe("标签", () => {
    it("listTags 应该 GET /api/tags", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => [{ id: 1, name: "工作" }] });

      const tags = await client.listTags();

      expect(new URL(lastUrl()).pathname).toBe("/api/tags");
      expect(tags).toEqual([{ id: 1, name: "工作" }]);
    });

    it("createTag 应该 POST name/color", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ id: 3, name: "工作" }) });

      await client.createTag({ name: "工作", color: "#00ff00" });

      expect(new URL(lastUrl()).pathname).toBe("/api/tags");
      expect(lastInit().method).toBe("POST");
      expect(lastHeaders()["If-Match"]).toBe('"0"');
      const body = lastBody();
      expect(body.name).toBe("工作");
      expect(body.color).toBe("#00ff00");
    });

    it("deleteTag 应该 DELETE 并带版本", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, status: 200, text: async () => "" });

      await client.deleteTag(3, 2);

      expect(new URL(lastUrl()).pathname).toBe("/api/tags/3");
      expect(lastInit().method).toBe("DELETE");
      expect(lastHeaders()["If-Match"]).toBe('"2"');
    });
  });

  describe("导入导出", () => {
    it("exportTasks(markdown) 应该返回文本内容", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, text: async () => "- [ ] 写周报" });

      const content = await client.exportTasks("markdown");

      expect(new URL(lastUrl()).pathname).toBe("/api/tasks/export");
      expect(lastQuery().get("format")).toBe("markdown");
      expect(content).toBe("- [ ] 写周报");
    });

    it("exportTasks(json) 应该返回原始 JSON 文本", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, text: async () => '{"version":1}' });

      const content = await client.exportTasks("json");

      expect(lastQuery().get("format")).toBe("json");
      expect(content).toBe('{"version":1}');
    });

    it("importTasks 应该 POST format 与 data", async () => {
      mockFetch.mockResolvedValueOnce({
        ok: true,
        json: async () => ({
          created_tasks: 1,
          created_subtasks: 0,
          created_projects: 0,
          created_tags: 1,
          errors: [],
        }),
      });

      const result = await client.importTasks("markdown", "- [ ] 写周报");

      expect(new URL(lastUrl()).pathname).toBe("/api/tasks/import");
      expect(lastInit().method).toBe("POST");
      const body = lastBody();
      expect(body.format).toBe("markdown");
      expect(body.data).toBe("- [ ] 写周报");
      expect(result.created_tasks).toBe(1);
      expect(result.created_tags).toBe(1);
    });
  });

  describe("统计", () => {
    it("getTaskStats 应该带时间范围", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ created: 1, completed: 2 }) });

      const stats = await client.getTaskStats({ from: "2026-12-01", to: "2026-12-31" });

      expect(new URL(lastUrl()).pathname).toBe("/api/stats/tasks");
      expect(lastQuery().get("from")).toBe("2026-12-01");
      expect(lastQuery().get("to")).toBe("2026-12-31");
      expect(stats.completed).toBe(2);
    });

    it("getTaskStats 不带范围时不应带 query", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ created: 0 }) });

      await client.getTaskStats();

      expect(new URL(lastUrl()).pathname).toBe("/api/stats/tasks");
      expect(lastUrl()).toBe(`${BASE}/api/stats/tasks`);
    });

    it("getFocusStats 应该带时间范围与分组方式", async () => {
      mockFetch.mockResolvedValueOnce({
        ok: true,
        json: async () => ({ total_seconds: 60, entries: [] }),
      });

      const focus = await client.getFocusStats({
        from: "2026-12-01",
        to: "2026-12-31",
        group_by: "project",
      });

      expect(new URL(lastUrl()).pathname).toBe("/api/stats/focus");
      expect(lastQuery().get("from")).toBe("2026-12-01");
      expect(lastQuery().get("to")).toBe("2026-12-31");
      expect(lastQuery().get("group_by")).toBe("project");
      expect(focus.total_seconds).toBe(60);
    });
  });

  describe("startTimer 关联任务", () => {
    it("应该把 taskId 透传为 task_id", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ status: "started" }) });

      await client.startTimer(undefined, { taskId: 42 });

      expect(new URL(lastUrl()).pathname).toBe("/api/start");
      expect(lastBody().task_id).toBe(42);
    });

    it("不带 taskId 时不应出现 task_id", async () => {
      mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ status: "started" }) });

      await client.startTimer(1, { mode: "countdown" });

      expect(lastBody().task_id).toBeUndefined();
      expect(lastBody().habit_id).toBe(1);
    });
  });
});
