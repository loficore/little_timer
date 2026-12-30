import { test, expect, type Page } from "@playwright/test";
import { getSettings, applySettings, applyTheme, waitForTheme } from "../helpers/settingsApi";

const baseURL = "http://127.0.0.1:5173";

function rgbOf(color: string): [number, number, number] {
  const m = color.match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/);
  if (!m) throw new Error(`无法解析颜色: ${color}`);
  return [Number(m[1]), Number(m[2]), Number(m[3])];
}

async function pageBackground(page: Page) {
  return page.evaluate(() => {
    const cs = getComputedStyle(document.documentElement);
    return { bg: cs.backgroundColor, bgImage: cs.backgroundImage };
  });
}

test.describe("主题渲染闭合", () => {
  test.describe.configure({ timeout: 60_000, mode: "serial" });

  test("浅色主题（默认空壁纸）必须是浅色底", async ({ page }) => {
    const baseline = await getSettings();
    try {
      await applyTheme(baseline, "light");
      await page.goto(baseURL);
      await waitForTheme(page, "light");

      const { bg, bgImage } = await pageBackground(page);
      const [r, g, b] = rgbOf(bg);
      expect(r, "浅色底偏亮").toBeGreaterThan(180);
      expect(g, "浅色底偏亮").toBeGreaterThan(180);
      expect(b, "浅色底偏亮").toBeGreaterThan(180);
      expect(bgImage, "未设壁纸时不应有背景图（含暗色兜底渐变）").toBe("none");
    } finally {
      await applySettings(baseline).catch(() => {});
    }
  });

  test("暗色主题无 light-mode 类且底为暗色", async ({ page }) => {
    const baseline = await getSettings();
    try {
      await applyTheme(baseline, "dark");
      await page.goto(baseURL);
      await waitForTheme(page, "dark");

      const { bg } = await pageBackground(page);
      const [r, g, b] = rgbOf(bg);
      expect(r, "暗色底偏暗").toBeLessThan(80);
      expect(g, "暗色底偏暗").toBeLessThan(80);
      expect(b, "暗色底偏暗").toBeLessThan(80);
    } finally {
      await applySettings(baseline).catch(() => {});
    }
  });
});
