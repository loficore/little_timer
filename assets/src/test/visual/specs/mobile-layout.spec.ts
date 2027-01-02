import { test, expect } from "@playwright/test";

const baseURL = "http://127.0.0.1:5173";

/**
 * 移动端专属的视觉回归。
 *
 * 背景：
 * - 底栏（.my-bottom-nav）在页面级截图里被 mask 掉了（版本/安全区差异会 churn 基线），
 *   等于底栏本身一直没有视觉基线；而底栏正是移动端的主导航，入口增减/错位/换行都看不见。
 * - 计时页顶部控制行（习惯选择 + 计时模式）在旧基线里是竖排两行（移动端空间不够就换行），
 *   桌面端是并排一行；本次改动要求移动端与桌面端一致（同行等分），
 *   因此给「控制行」单独一份基线，任何一方回退成竖排都会被基线卡住。
 *
 * 只在移动端 viewport 生效（桌面端无底栏，且控制行桌面基线由 timer.spec.ts 覆盖）。
 */
test.describe("移动端布局 VRT", () => {
  test.beforeEach(async ({ page }) => {
    const viewport = page.viewportSize();
    test.skip(
      !!viewport && viewport.width >= 1024,
      "桌面端无底部导航，且控制行桌面基线由 timer.spec.ts 覆盖",
    );
    await page.goto(baseURL);
    await page.waitForLoadState("networkidle");
  });

  test("底部导航（单行入口）", async ({ page }) => {
    const nav = page.locator('[data-testid="bottom-nav"]');
    await expect(nav).toBeVisible();

    const tops = await page.locator(".my-bottom-nav-item").evaluateAll((els) =>
      els.map((el) => Math.round(el.getBoundingClientRect().top)),
    );
    expect(tops.length, "底栏至少要有 2 个入口").toBeGreaterThanOrEqual(2);
    expect(new Set(tops).size, "所有底栏入口必须同一行").toBe(1);

    await expect(nav).toHaveScreenshot("mobile-bottom-nav.png", { maxDiffPixels: 100 });
  });

  test("计时页控制行（习惯选择 + 计时模式同行）", async ({ page }) => {
    const row = page.locator('[data-testid="timer-control-row"]');
    await expect(row).toBeVisible();

    const habitBtn = page.locator('[data-testid="timer-habit-picker"]');
    const modeBtn = page.locator('[data-testid="mode-selector"]');
    await expect(habitBtn).toBeVisible();
    await expect(modeBtn).toBeVisible();

    const [habitBox, modeBox] = await Promise.all([habitBtn.boundingBox(), modeBtn.boundingBox()]);
    expect(habitBox, "习惯选择按钮必须有尺寸").not.toBeNull();
    expect(modeBox, "计时模式按钮必须有尺寸").not.toBeNull();
    expect(
      Math.abs(habitBox!.y - modeBox!.y),
      "习惯选择与计时模式必须同一水平线（不允许竖排换行）",
    ).toBeLessThanOrEqual(2);
    expect(
      Math.abs(habitBox!.width - modeBox!.width),
      "两者宽度应相等（等分整行）",
    ).toBeLessThanOrEqual(2);

    await expect(row).toHaveScreenshot("mobile-timer-control-row.png", { maxDiffPixels: 100 });
  });
});
