import { expect, type Page } from "@playwright/test";
import http from "http";

export interface SettingsSnapshot {
  basic: Record<string, unknown>;
  clock_defaults?: unknown;
}

/** worker 级 node http 直连后端，不依赖浏览器 fixture（测试超时后仍可还原） */
export function requestSettings(
  method: "GET" | "POST",
  body?: unknown,
): Promise<SettingsSnapshot> {
  return new Promise((resolve, reject) => {
    const payload = body === undefined ? undefined : Buffer.from(JSON.stringify(body));
    const req = http.request(
      {
        hostname: "127.0.0.1",
        port: 8080,
        path: "/api/settings",
        method,
        headers: {
          "Content-Type": "application/json",
          ...(method === "POST"
            ? { "If-Match": '"0"', "Content-Length": payload!.byteLength }
            : {}),
        },
      },
      (res) => {
        let text = "";
        res.on("data", (c) => (text += c));
        res.on("end", () => {
          if (res.statusCode !== 200) {
            reject(new Error(`${method} /api/settings → ${res.statusCode}: ${text.slice(0, 200)}`));
            return;
          }
          try {
            resolve(JSON.parse(text) as SettingsSnapshot);
          } catch (e) {
            reject(e as Error);
          }
        });
      },
    );
    req.on("error", reject);
    if (payload) req.write(payload);
    req.end();
  });
}

export function getSettings(): Promise<SettingsSnapshot> {
  return requestSettings("GET");
}

export function applySettings(s: SettingsSnapshot): Promise<SettingsSnapshot> {
  return requestSettings("POST", s);
}

export async function applyTheme(
  baseline: SettingsSnapshot,
  theme: "dark" | "light",
): Promise<void> {
  await applySettings({ ...baseline, basic: { ...baseline.basic, theme_mode: theme } });
}

export async function waitForTheme(page: Page, theme: "dark" | "light"): Promise<void> {
  await page.waitForLoadState("load");
  await expect
    .poll(
      async () =>
        page.evaluate(() => document.documentElement.classList.contains("light-mode")),
      { message: `等待主题生效: ${theme}`, timeout: 15000 },
    )
    .toBe(theme === "light");
}
