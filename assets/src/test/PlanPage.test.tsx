import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/preact";
import { PlanPage } from "../PlanPage";

vi.mock("../utils/i18n", () => ({ t: (key: string) => key }));
vi.mock("../utils/logger", () => ({ logError: vi.fn(), logPerf: vi.fn(), logLifecycle: vi.fn() }));
// SchedulePage 通过 useScheduler 打 API —— 这里只测容器布局，全部打桩。
vi.mock("../utils/apiClientSingleton", () => ({
  getAPIClient: () => ({
    listTasks: vi.fn().mockResolvedValue([]),
    runSchedulePreview: vi.fn().mockResolvedValue(null),
    applySchedulePlacements: vi.fn().mockResolvedValue({}),
  }),
}));

describe("PlanPage", () => {
  it("渲染调度面板", () => {
    render(<PlanPage />);
    expect(screen.getByTestId("plan-panel-schedule")).toBeTruthy();
  });

  it("不再渲染回顾 tab", () => {
    render(<PlanPage />);
    expect(screen.queryByTestId("plan-tab-review")).toBeNull();
    expect(screen.queryByTestId("plan-panel-review")).toBeNull();
  });
});
