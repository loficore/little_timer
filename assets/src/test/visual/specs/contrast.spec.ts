import { test, expect, type Page } from "@playwright/test";
import { expectButtonContrast } from "../helpers/contrast";
import { getSettings, applySettings, applyTheme, waitForTheme } from "../helpers/settingsApi";


const baseURL = "http://127.0.0.1:5173";

type PageId = "timer" | "habits" | "plan" | "settings";

const CASES: Array<[name: string, page: PageId, testid: string, min: number]> = [
  ["timer 开始", "timer", "timer-start", 4.5],
  ["timer 重置", "timer", "timer-reset", 4.5],
  ["习惯集添加", "habits", "create-habit-set", 4.5],
  ["调度运行", "plan", "run-scheduler", 4.5],
  ["壁纸入口", "settings", "wallpaper-entry", 3.0],
];

async function gotoPage(page: Page, id: PageId): Promise<void> {
  await page.locator(`[data-testid="nav-${id}"]:visible`).first().click();
  if (id === "settings") {
    await page.locator('[data-testid="tab-basic"]:visible').first().click();
  }
  await page.waitForTimeout(400);
}

test.describe("按钮 WCAG AA 对比度像素断言", () => {
  // 共享后端 theme_mode：与 timer.spec 一样强制单 worker，避免并行互踩
  test.describe.configure({ timeout: 180_000, mode: "serial" });
  for (const theme of ["dark", "light"] as const) {
    test(`按钮对比度 AA (${theme})`, async ({ page }) => {
      const baseline = await getSettings();
      try {
        await applyTheme(baseline, theme);
        await page.goto(baseURL);
        await waitForTheme(page, theme);
        for (const [name, pg, id, min] of CASES) {
          await gotoPage(page, pg);
          await expectButtonContrast(
            page.locator(`[data-testid="${id}"]:visible`).first(),
            min,
            `${name} (${theme})`,
          );
        }
      } finally {
        // 还原为读取时的设置（globalSetup 基线为 light），避免污染其余 VRT 用例
        await applySettings(baseline).catch(() => {});
      }
    });
  }
});
