import { test, expect, Page, request as playwrightRequest } from "@playwright/test";
import type { APIRequestContext, APIResponse } from "@playwright/test";

const baseURL = "http://127.0.0.1:5173";
const apiURL = "http://127.0.0.1:8080";

/**
 * 固定浏览器时钟，让日历视图的月份标题与网格不随真实日期变化，
 * 避免 VRT 基线每月 churn。
 */
const FIXED_TIME = new Date("2026-01-15T10:00:00Z");
const SCHEDULED_START_1 = Math.floor(Date.parse("2026-01-15T09:30:00Z") / 1000);
const SCHEDULED_END_1 = Math.floor(Date.parse("2026-01-15T10:30:00Z") / 1000);
const SCHEDULED_START_2 = Math.floor(Date.parse("2026-01-15T14:00:00Z") / 1000);
const SCHEDULED_END_2 = Math.floor(Date.parse("2026-01-15T15:00:00Z") / 1000);

// 浏览器本地时区固定为 UTC，让日历把排期时间归到确定的日期格。
test.use({ timezoneId: "UTC" });

interface SeededTask {
  id: number;
  version: number;
}

interface SeededData {
  weeklyTaskId: number;
}

let seeded: SeededData;

/**
 * 版本号来自 GET /api/version（随 tag / 构建变化），VRT 一律遮掉，
 * 避免每次发版都 churn 基线。底部导航同理（移动端安全区差异）。
 */
function unstableMasks(page: Page) {
  return [page.locator(".my-bottom-nav"), page.locator('[data-testid="app-version"]')];
}

/** 带 ConflictGuard 版本头的 mutation 请求；失败时抛出带响应正文的错误。 */
async function mutate(
  ctx: APIRequestContext,
  method: "POST" | "PATCH" | "DELETE",
  path: string,
  version: number | string,
  data?: unknown,
): Promise<APIResponse> {
  const res = await ctx.fetch(path, {
    method,
    headers: {
      "If-Match": `"${version}"`,
      ...(data !== undefined ? { "Content-Type": "application/json" } : {}),
    },
    ...(data !== undefined ? { data } : {}),
  });
  if (!res.ok()) {
    throw new Error(`${method} ${path} -> ${res.status()} ${await res.text()}`);
  }
  return res;
}

/** 清空待办相关数据，保证截图只包含本 spec 创建的确定性种子。 */
async function resetTaskData(ctx: APIRequestContext): Promise<void> {
  const tasksRes = await ctx.get("/api/tasks?include_archived=true&limit=1000");
  expect(tasksRes.ok(), "list tasks for cleanup").toBeTruthy();
  const tasks = (await tasksRes.json()) as Array<{
    id: number;
    version: number;
    parent_id?: number | null;
  }>;
  // 先删子任务，再删顶层任务。
  const ordered = [
    ...tasks.filter((t) => t.parent_id != null),
    ...tasks.filter((t) => t.parent_id == null),
  ];
  for (const task of ordered) {
    await mutate(ctx, "DELETE", `/api/tasks/${task.id}`, task.version);
  }

  const tagsRes = await ctx.get("/api/tags");
  expect(tagsRes.ok(), "list tags for cleanup").toBeTruthy();
  const tags = (await tagsRes.json()) as Array<{ id: number; version: number }>;
  for (const tag of tags) {
    await mutate(ctx, "DELETE", `/api/tags/${tag.id}`, tag.version);
  }

  const projectsRes = await ctx.get("/api/projects?include_archived=true");
  expect(projectsRes.ok(), "list projects for cleanup").toBeTruthy();
  const projects = (await projectsRes.json()) as Array<{ id: number; version: number }>;
  for (const project of projects) {
    await mutate(ctx, "DELETE", `/api/projects/${project.id}`, project.version);
  }
}

/** 通过 HTTP API 灌入确定性待办数据（覆盖 inbox / active / done 与项目/标签/子任务）。 */
async function seedTaskData(ctx: APIRequestContext): Promise<SeededData> {
  await resetTaskData(ctx);

  const projectRes = await mutate(ctx, "POST", "/api/projects", 0, {
    name: "工作",
    color: "#6366f1",
  });
  const project = (await projectRes.json()) as { id: number };

  await mutate(ctx, "POST", "/api/tags", 0, { name: "重要", color: "#ef4444" });
  await mutate(ctx, "POST", "/api/tags", 0, { name: "生活", color: "#22c55e" });

  // 1) inbox：有截止日期与标签
  const inboxRes = await mutate(ctx, "POST", "/api/tasks", 0, {
    title: "整理收件箱",
    due_date: "2026-01-20",
    estimated_minutes: 30,
    priority_score: 3,
    tags: ["重要"],
  });
  const inboxTask = (await inboxRes.json()) as SeededTask;
  await mutate(ctx, "PATCH", `/api/tasks/${inboxTask.id}`, inboxTask.version, {
    status: "inbox",
  });

  // 2) active：完整字段 + 两个子任务（一个已完成、一个进行中）
  const weeklyRes = await mutate(ctx, "POST", "/api/tasks", 0, {
    title: "写周报",
    notes: "总结本周进展与下周计划",
    project_id: project.id,
    tags: ["重要"],
    due_date: "2026-01-16",
    scheduled_start: SCHEDULED_START_1,
    scheduled_end: SCHEDULED_END_1,
    estimated_minutes: 60,
    priority_score: 4,
    urgency_score: 6,
    energy_required: 2,
    context_tag: "深度工作",
  });
  const weekly = (await weeklyRes.json()) as SeededTask;
  const activeRes = await mutate(ctx, "PATCH", `/api/tasks/${weekly.id}`, weekly.version, {
    status: "active",
  });
  const weeklyActive = (await activeRes.json()) as SeededTask;

  const sub1Res = await mutate(ctx, "POST", `/api/tasks/${weekly.id}/subtasks`, 0, {
    title: "收集项目数据",
    estimated_minutes: 20,
    order_index: 0,
  });
  const sub1 = (await sub1Res.json()) as { id: number; version: number };
  await mutate(
    ctx,
    "PATCH",
    `/api/tasks/${weekly.id}/subtasks/${sub1.id}`,
    sub1.version,
    { status: "done" },
  );
  await mutate(ctx, "POST", `/api/tasks/${weekly.id}/subtasks`, 0, {
    title: "撰写初稿",
    estimated_minutes: 40,
    order_index: 1,
  });

  // 3) active：日历里第二个时间块
  const meetingRes = await mutate(ctx, "POST", "/api/tasks", 0, {
    title: "准备周会",
    project_id: project.id,
    tags: ["重要"],
    due_date: "2026-01-15",
    scheduled_start: SCHEDULED_START_2,
    scheduled_end: SCHEDULED_END_2,
    estimated_minutes: 45,
  });
  const meeting = (await meetingRes.json()) as SeededTask;
  await mutate(ctx, "PATCH", `/api/tasks/${meeting.id}`, meeting.version, {
    status: "active",
  });

  // 4) done：已完成分组 / 看板列
  const doneRes = await mutate(ctx, "POST", "/api/tasks", 0, {
    title: "购买日用品",
    tags: ["生活"],
    estimated_minutes: 15,
  });
  const done = (await doneRes.json()) as SeededTask;
  await mutate(ctx, "PATCH", `/api/tasks/${done.id}`, done.version, {
    status: "done",
  });

  // 5) inbox：只有截止日期（日历里显示截止标记）
  const reimburseRes = await mutate(ctx, "POST", "/api/tasks", 0, {
    title: "提交报销单",
    due_date: "2026-01-22",
  });
  const reimburse = (await reimburseRes.json()) as SeededTask;
  await mutate(ctx, "PATCH", `/api/tasks/${reimburse.id}`, reimburse.version, {
    status: "inbox",
  });

  return { weeklyTaskId: weeklyActive.id };
}

/** 把视图滚到滚动容器顶部（顶栏固定在滚动容器外，仍留在画面里）。 */
async function scrollViewToTop(page: Page, testId: string): Promise<void> {
  await page.locator(`[data-testid="${testId}"]`).evaluate((el) => {
    const container = el.closest(".overflow-y-auto") as HTMLElement | null;
    if (!container) return;
    const delta =
      el.getBoundingClientRect().top - container.getBoundingClientRect().top;
    container.scrollTop += delta;
  });
  await page.waitForTimeout(300);
}

async function openTasksPage(page: Page): Promise<void> {
  await page.clock.setFixedTime(FIXED_TIME);
  await page.goto(baseURL);
  await page.waitForLoadState("networkidle");
  await page.locator('[data-testid="nav-tasks"]:visible').first().click();
  await page.locator('[data-testid="task-filter-bar"]').waitFor({ state: "visible" });
  await page.waitForLoadState("networkidle");
  await page.waitForTimeout(400);
}

test.describe("TasksPage VRT 截图测试", () => {
  test.beforeAll(async () => {
    const ctx = await playwrightRequest.newContext({ baseURL: apiURL });
    try {
      seeded = await seedTaskData(ctx);
    } finally {
      await ctx.dispose();
    }
  });

  test("待办列表视图截图", async ({ page }) => {
    await openTasksPage(page);
    await expect(page.locator('[data-testid="task-list-view"]')).toBeVisible();
    await expect(page.locator(`[data-testid="task-item-${seeded.weeklyTaskId}"]`)).toBeVisible();
    await scrollViewToTop(page, "task-list-view");
    await expect(page).toHaveScreenshot("tasks-list-view.png", {
      maxDiffPixels: 100,
      mask: unstableMasks(page),
    });
  });

  test("待办看板视图截图", async ({ page }) => {
    await openTasksPage(page);
    await page.locator('[data-testid="tasks-view-board"]').click();
    await expect(page.locator('[data-testid="task-board-view"]')).toBeVisible();
    await expect(page.locator('[data-testid="board-column-active"]')).toBeVisible();
    await scrollViewToTop(page, "task-board-view");
    await expect(page).toHaveScreenshot("tasks-board-view.png", {
      maxDiffPixels: 100,
      mask: unstableMasks(page),
    });
  });

  test("待办日历视图截图", async ({ page }) => {
    await openTasksPage(page);
    await page.locator('[data-testid="tasks-view-calendar"]').click();
    await expect(page.locator('[data-testid="task-calendar-view"]')).toBeVisible();
    await expect(page.locator('[data-testid="calendar-month-title"]')).toHaveText("2026年1月");
    await expect(page.locator('[data-testid="calendar-day-2026-01-15"]')).toBeVisible();
    await scrollViewToTop(page, "task-calendar-view");
    await expect(page).toHaveScreenshot("tasks-calendar-view.png", {
      maxDiffPixels: 100,
      mask: unstableMasks(page),
    });
  });

  test("任务编辑弹窗截图", async ({ page }) => {
    await openTasksPage(page);
    await page.locator(`[data-testid="task-open-${seeded.weeklyTaskId}"]`).click();
    await expect(page.locator('[data-testid="task-edit-modal"]')).toBeVisible();
    await expect(page.locator('[data-testid="task-edit-title"]')).toHaveValue("写周报");
    await page.waitForTimeout(400);
    // 弹窗打开时底部导航被遮罩盖住，不再 mask，避免把移动端弹窗 footer 涂成色块。
    await expect(page).toHaveScreenshot("tasks-edit-modal.png", {
      maxDiffPixels: 100,
    });
  });
});
