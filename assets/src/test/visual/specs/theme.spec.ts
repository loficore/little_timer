import { test, expect, type Page } from "@playwright/test";
import { getSettings, applySettings, applyTheme, waitForTheme } from "../helpers/settingsApi";
import { decodePng } from "../../../utils/color";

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

/** 截图采样页面空白处的实际像素（计时页 y=600 处无内容） */
async function blankAreaPixel(page: Page): Promise<[number, number, number]> {
  const buf = await page.screenshot();
  const { pixels } = decodePng(buf as Buffer);
  const p = pixels[600][195];
  return [p[0], p[1], p[2]];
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

  test("浅色主题下壁纸 404 仍回落主题底色", async ({ page }) => {
    const baseline = await getSettings();
    try {
      await applySettings({
        ...baseline,
        basic: { ...baseline.basic, theme_mode: "light", wallpaper: "local:missing.png" },
      });
      await page.goto(baseURL);
      await waitForTheme(page, "light");
      await page.waitForTimeout(500);

      const [r, g, b] = await blankAreaPixel(page);
      expect(r, "壁纸失败后应落回浅色底").toBeGreaterThan(150);
      expect(g).toBeGreaterThan(150);
      expect(b).toBeGreaterThan(150);
    } finally {
      await applySettings(baseline).catch(() => {});
    }
  });
  test("壁纸失败后切主题，底色跟随新主题（不刷新页面）", async ({ page }) => {
    const baseline = await getSettings();
    try {
      await applySettings({
        ...baseline,
        basic: { ...baseline.basic, theme_mode: "dark", wallpaper: "local:missing.png" },
      });
      await page.goto(baseURL);
      await waitForTheme(page, "dark");
      await page.waitForTimeout(300);

      const before = await blankAreaPixel(page);
      expect(before[0], "初始应为暗色底").toBeLessThan(80);

      // 模拟界面内切主题：applyTheme 只切 html 的 light-mode 类，不重新挂载
      await page.evaluate(() => document.documentElement.classList.add("light-mode"));
      await page.waitForTimeout(200);

      const after = await blankAreaPixel(page);
      expect(after[0], "切到浅色后底色应跟随之变浅").toBeGreaterThan(150);
      expect(after[1]).toBeGreaterThan(150);
      expect(after[2]).toBeGreaterThan(150);
    } finally {
      await applySettings(baseline).catch(() => {});
    }
  });
});
