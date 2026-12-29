/**
 * scheduler.spec.ts — Scheduler 端到端冒烟(spec §3.1 / §5 / §8)。
 *
 * 覆盖的 user journey:
 *   1. 通过 HTTP API 建一条带 runId 的任务并写入 5 维评分
 *      (priority=4 / urgency=8 / energy=2 / context="编码");
 *   2. 跳到 /s,确认侧栏任务评分面板同步显示 P4 + 编码;
 *   3. 打开评分编辑面板,验证 5 维评分已落到任务行;
 *   4. 点 "Run Scheduler",确认任务出现在 Timeline 上。
 *
 * 兼容桌面 (≥lg) 和移动 (<lg) 两种布局:导航按钮在 `<aside>` 与
 * `<nav data-testid="bottom-nav">` 各一份,任一可见即可点击。
 *
 * 适配 ConflictGuard 的事实: /api 路由组的 mutation 必须带
 * `If-Match: "<version>"`;否则中间件 400。
 */

import { test, expect, request, type Page } from "@playwright/test";

const baseURL = "http://127.0.0.1:5173";
const apiURL = "http://127.0.0.1:8080";

/** 桌面与移动的导航按钮分别落在 <aside> 和 <nav data-testid="bottom-nav">。 */
async function clickNav(page: Page, name: "nav-plan") {
  const sidebarBtn = page.locator(`aside [data-testid="${name}"]`);
  const bottomBtn = page.locator(`nav[data-testid="bottom-nav"] [data-testid="${name}"]`);
  if (await sidebarBtn.first().isVisible().catch(() => false)) {
    await sidebarBtn.first().click();
  } else {
    await bottomBtn.first().click();
  }
}

test.describe("Scheduler E2E", () => {
  test("创建任务 → 评分 → SchedulePage 排进 Timeline", async ({ page }) => {
    // 唯一标题:e2e.db 在 project 链中累积任务,固定标题会让过滤器匹配到旧任务;
    // 带上 runId 让所有断言只命中本次创建的新任务,跨 project 也保持隔离。
    const runId = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
    const taskTitle = `写报告-${runId}`;

    // 1) 直接走 HTTP API 建任务并写评分。
    const ctx = await request.newContext({ baseURL: apiURL });
    const created = await ctx.post("/api/tasks", {
      headers: { "If-Match": '"0"' },
      data: { title: taskTitle, notes: "" },
    });
    expect(created.ok()).toBeTruthy();
    const task = (await created.json()) as { id: number; version: number };

    const withMinutes = await ctx.patch(`/api/tasks/${task.id}`, {
      headers: { "If-Match": `"${task.version}"` },
      data: { estimated_minutes: 30 },
    });
    expect(withMinutes.ok()).toBeTruthy();
    const withMinutesTask = (await withMinutes.json()) as { version: number };

    const scored = await ctx.patch(`/api/tasks/${task.id}/scores`, {
      headers: { "If-Match": `"${withMinutesTask.version}"` },
      data: {
        version: withMinutesTask.version,
        priority_score: 4,
        urgency_score: 8,
        energy_required: 2,
        context_tag: "编码",
      },
    });
    expect(scored.ok()).toBeTruthy();
    await ctx.dispose();

    await page.goto(baseURL);
    await page.waitForLoadState("networkidle");

    // 2) 跳到 /s,确认侧栏「本次任务」评分面板同步。
    await clickNav(page, "nav-plan");
    const sidebar = page.getByTestId("schedule-tasks");
    await expect(sidebar).toBeVisible({ timeout: 5000 });
    const myTaskRow = sidebar.locator("li").filter({ hasText: taskTitle }).first();
    await expect(myTaskRow).toBeVisible({ timeout: 5000 });
    await expect(myTaskRow.getByText("P4", { exact: true })).toBeVisible();
    // context_tag "编码" 是 div 内联拼接的末段文本,div 整体文本更长,用 substring 匹配。
    await expect(myTaskRow.getByText(/编码/)).toBeVisible();

    // 3) 打开评分编辑面板,核对 5 维评分。
    await page.getByTestId(`edit-task-${task.id}`).click();
    const panel = page.getByTestId("score-edit-panel");
    await expect(panel).toBeVisible({ timeout: 5000 });
    await expect(panel.getByTestId("priority-value")).toHaveText("4");
    await expect(panel.getByTestId("urgency-value")).toHaveText("8");
    await expect(panel.getByTestId("energy-2")).toBeChecked();
    await expect(panel.getByTestId("context-select")).toHaveValue("编码");
    // 关闭编辑面板(按钮 toggle)。
    await page.getByTestId(`edit-task-${task.id}`).click();
    await expect(panel).toBeHidden({ timeout: 3000 });

    // 4) 跑 Scheduler,确认本次任务进入 Timeline。
    await page.getByTestId("run-scheduler").click();
    const block = page
      .locator('[data-testid^="task-block-"]')
      .filter({ hasText: taskTitle })
      .first();
    await expect(block).toBeVisible({ timeout: 10000 });
    await expect(block.getByTestId("priority-badge")).toHaveText("P4");
  });
});
