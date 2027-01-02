import { test, expect } from "@playwright/test";

const baseURL = "http://127.0.0.1:5173";

test.describe("移动端底部导航布局", () => {
  test("底栏入口排成单行（不因列数写死而换行）", async ({ page }) => {
    const viewport = page.viewportSize();
    if (viewport && viewport.width >= 1024) {
      test.skip(true, "桌面端无底部导航");
    }
    await page.goto(baseURL);
    await page.waitForLoadState("networkidle");

    const nav = page.locator(".my-bottom-nav");
    await expect(nav).toBeVisible();

    const box = await nav.boundingBox();
    expect(box, "底栏必须有尺寸").not.toBeNull();
    expect(box!.height, "底栏应为单行（≤70px），不得换行成两排").toBeLessThanOrEqual(70);

    const tops = await page.locator(".my-bottom-nav-item").evaluateAll((els) =>
      els.map((el) => Math.round(el.getBoundingClientRect().top)),
    );
    expect(new Set(tops).size, "所有底栏入口必须同一行").toBe(1);
  });

  test("列数随入口数量自适应（grid-auto-flow: column）", async ({ page }) => {
    const viewport = page.viewportSize();
    if (viewport && viewport.width >= 1024) {
      test.skip(true, "桌面端无底部导航");
    }
    await page.goto(baseURL);
    await page.waitForLoadState("networkidle");
    const flow = await page.locator(".my-bottom-nav").evaluate(
      (el) => getComputedStyle(el).gridAutoFlow,
    );
    expect(flow, "底栏应使用自动列流，列数不写死").toBe("column");
  });

  test("计时页主操作按钮位于视口下半区", async ({ page }) => {
    const viewport = page.viewportSize();
    if (viewport && viewport.width >= 1024) {
      test.skip(true, "桌面端不校验移动端计时页布局");
    }
    await page.goto(baseURL);
    await page.waitForLoadState("networkidle");
    const box = await page.locator('[data-testid="timer-start"]').boundingBox();
    expect(box).not.toBeNull();
    expect(box!.y, "开始按钮应位于视口下半区").toBeGreaterThan(viewport!.height * 0.55);
  });
});
