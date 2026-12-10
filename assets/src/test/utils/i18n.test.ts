import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import {
  t,
  setLanguage,
  getCurrentLanguage,
  getMessages,
  zhMessages,
  enMessages,
  jpMessages,
} from "../../utils/i18n";

describe("t", () => {
  beforeEach(async () => {
    await setLanguage("ZH");
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("路径不存在时返回原路径", () => {
    expect(t("nonexistent.key")).toBe("nonexistent.key");
  });

  it("命中真实翻译并替换参数", () => {
    expect(t("validation.save_error", { error: "磁盘已满" })).toBe("保存设置失败: 磁盘已满");
  });
});

describe("setLanguage", () => {
  it("应该切换到英文", async () => {
    await setLanguage("EN");
    expect(getCurrentLanguage()).toBe("EN");
    expect(t("common.save")).toBe("Save");
  });

  it("应该切换到日文", async () => {
    await setLanguage("JP");
    expect(getCurrentLanguage()).toBe("JP");
  });

  it("语言不区分大小写", async () => {
    await setLanguage("en");
    expect(getCurrentLanguage()).toBe("EN");
  });
});

describe("getMessages", () => {
  it("应该返回当前语言的消息对象", () => {
    setLanguage("ZH");
    const messages = getMessages();
    expect(messages).toHaveProperty("common");
  });
});

describe("i18n 资源", () => {
  it("zh/en/jp 的 key 集合必须一致", () => {
    const keys = (o: any, p = ""): string[] =>
      Object.entries(o).flatMap(([k, v]) =>
        v && typeof v === "object" ? keys(v, `${p}${k}.`) : [`${p}${k}`]);
    const zh = keys(zhMessages), en = keys(enMessages), jp = keys(jpMessages);
    expect(en.sort()).toEqual(zh.sort());
    expect(jp.sort()).toEqual(zh.sort());
  });
});
