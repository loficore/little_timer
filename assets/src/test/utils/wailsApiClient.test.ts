import { describe, it, expect, vi } from "vitest";
import { WailsAPIClient } from "../../utils/wailsApiClient";
import { UnsupportedOnPlatformError } from "../../utils/platformApi";
import { ResetCredentials } from "../stubs/wails-bindings";

// Android 上 Wails 绑定未暴露的域：入口已由 capabilities 隐藏，
// 这些方法存在只为满足 PlatformApi，并给出可读的兜底错误。
const UNSUPPORTED_METHODS: Array<[string, () => Promise<unknown>]> = (() => {
  const c = new WailsAPIClient();
  return [
    ["createTask", () => c.createTask({ title: "t" })],
    ["listTasks", () => c.listTasks()],
    ["getTask", () => c.getTask(1)],
    ["updateTask", () => c.updateTask(1, {})],
    ["deleteTask", () => c.deleteTask(1, 1)],
    ["createSubtask", () => c.createSubtask(1, { title: "t", estimated_minutes: 1, order_index: 0 }, 1)],
    ["updateSubtask", () => c.updateSubtask(1, 2, {}, 1)],
    ["deleteSubtask", () => c.deleteSubtask(1, 2, 1)],
    ["toggleSubtask", () => c.toggleSubtask(1, 2, "done", 1)],
    ["patchTaskScores", () => c.patchTaskScores(1, { version: 1 })],
    ["listProjects", () => c.listProjects()],
    ["createProject", () => c.createProject({ name: "p" })],
    ["updateProject", () => c.updateProject(1, { name: "p" }, 1)],
    ["deleteProject", () => c.deleteProject(1, 1)],
    ["listTags", () => c.listTags()],
    ["createTag", () => c.createTag({ name: "t" })],
    ["deleteTag", () => c.deleteTag(1, 1)],
    ["exportTasks", () => c.exportTasks("markdown")],
    ["importTasks", () => c.importTasks("markdown", "- [ ] t")],
    ["getTaskStats", () => c.getTaskStats()],
    ["getFocusStats", () => c.getFocusStats({ group_by: "task" })],
    ["runSchedulePreview", () => c.runSchedulePreview("2026-11-07")],
    ["runScheduleApply", () => c.runScheduleApply("2026-11-07")],
    ["applySchedulePlacements", () => c.applySchedulePlacements([])],
    ["lockCredentials", () => c.lockCredentials()],
  ];
})();

const assertUnsupported = async (call: () => Promise<unknown>) => {
  const err = await call().catch((e) => e as Error);
  expect(err).toBeInstanceOf(UnsupportedOnPlatformError);
  expect(err.name).toBe("UnsupportedOnPlatformError");
  // 内部术语不得泄露给用户。
  expect(err.message).not.toMatch(/not implemented|Wails|Android/i);
};

describe("WailsAPIClient 平台不支持的方法", () => {
  it.each(UNSUPPORTED_METHODS)("%s 抛 UnsupportedOnPlatformError 且不含内部术语", async (_name, call) => {
    await assertUnsupported(call);
  });
});

describe("WailsAPIClient 与 PlatformApi 一致的认证接口", () => {
  it("setAuthToken / getAuthToken 与 APIClient 语义一致", () => {
    const c = new WailsAPIClient();
    expect(c.getAuthToken()).toBeNull();
    c.setAuthToken("token-1");
    expect(c.getAuthToken()).toBe("token-1");
    c.setAuthToken(null);
    expect(c.getAuthToken()).toBeNull();
  });
});

describe("WailsAPIClient 凭据重置", () => {
  // 安卓此前没有重置出口：Wails 客户端直接抛 unsupported，用户点「重置凭据」
  // 只得到一句报错。现在它必须真的调 Wails 绑定（与桌面 HTTP 路径共用同一
  // 份 app 层实现）。
  it("resetCredentials 走 BackupService.ResetCredentials 绑定", async () => {
    const c = new WailsAPIClient();

    await c.resetCredentials();

    expect(ResetCredentials).toHaveBeenCalledTimes(1);
  });

  it("resetCredentials 不抛 UnsupportedOnPlatformError", async () => {
    const c = new WailsAPIClient();

    const err = await c.resetCredentials().then(() => null, (e) => e as Error);
    expect(err).toBeNull();
  });
});
