import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, waitFor, fireEvent } from "@testing-library/preact";
import { StatsPage } from "../Stats";

const apiMock = vi.hoisted(() => ({
  getHabits: vi.fn().mockResolvedValue([]),
  getSessions: vi.fn().mockResolvedValue([]),
  getTaskStats: vi.fn().mockResolvedValue({ created: 0, completed: 0, overdue_open: 0, by_project: [], by_tag: [] }),
  getFocusStats: vi.fn().mockResolvedValue({ entries: [] }),
}));
vi.mock("../utils/apiClientSingleton", () => ({
  getAPIClient: vi.fn(() => apiMock),
}));

const caps = vi.hoisted(() => ({ tasks: true }));
vi.mock("../utils/platformApi", () => ({
  get capabilities() {
    return { timer: true, habits: true, backup: true, settings: true, credentials: true, wallpaper: true, tasks: caps.tasks };
  },
  isAndroid: false,
  UnsupportedOnPlatformError: class extends Error {},
}));

vi.mock("../utils/i18n", () => ({
  t: (key: string, params?: Record<string, unknown>) => {
    const translations: Record<string, string> = {
      "stats.title": "统计",
      "stats.today": "今天",
      "stats.this_week": "本周",
      "stats.this_month": "本月",
      "stats.all": "全部",
      "stats.total_focus_time": "总专注时间",
      "stats.completion_count": "完成次数",
      "stats.time_distribution": "时间分布",
      "stats.daily_trend": "每日趋势",
      "stats.no_data": "暂无数据",
      "common.hours": "小时",
      "common.minutes": "分钟",
    };
    let result = translations[key] || key;
    if (params) {
      Object.entries(params).forEach(([k, v]) => {
        result = result.replace(`{${k}}`, String(v));
      });
    }
    return result;
  },
}));

vi.mock("../utils/formatters", () => ({
  getToday: vi.fn(() => "2024-01-15"),
  getDaysAgo: vi.fn((days: number) => {
    const date = new Date();
    date.setDate(date.getDate() - days);
    return date.toISOString().split("T")[0];
  }),
}));

vi.mock("../utils/logger", () => ({
  isPerfDebugEnabled: vi.fn(() => false),
  isWebViewRuntime: vi.fn(() => false),
  logError: vi.fn(),
  logPerf: vi.fn(),
}));

// 图表库收敛（Task 4）：统计页只剩 chart.js 一套，任何对 apexcharts 的加载都必须失败。
const apexChartsMock = vi.hoisted(() => ({ loaded: false }));

vi.mock("apexcharts", () => {
  apexChartsMock.loaded = true;
  throw new Error("apexcharts should not be loaded");
});

const chartJsMock = vi.hoisted(() => {
  const instances: Array<Record<string, any>> = [];

  function ChartMock(this: Record<string, any>, canvas: unknown, config: Record<string, any>) {
    this.canvas = canvas;
    this.config = config;
    this.data = config.data;
    this.options = config.options;
    this.update = vi.fn();
    this.destroy = vi.fn();
    instances.push(this);
  }

  ChartMock.register = vi.fn();

  return { instances, Chart: ChartMock, registerables: [] as unknown[] };
});

vi.mock("chart.js", () => ({
  Chart: chartJsMock.Chart,
  registerables: chartJsMock.registerables,
}));

describe("StatsPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    caps.tasks = true;
    chartJsMock.instances.length = 0;
    apexChartsMock.loaded = false;
  });

  it("应该渲染统计页面", () => {
    const { container } = render(<StatsPage />);
    expect(container.textContent).toContain("统计");
  });

  it("应该显示时间范围筛选按钮", () => {
    render(<StatsPage />);
    expect(screen.getByText("今天")).toBeTruthy();
    expect(screen.getByText("本周")).toBeTruthy();
    expect(screen.getByText("本月")).toBeTruthy();
  });

  it("应该显示全部习惯筛选按钮", () => {
    render(<StatsPage />);
    expect(screen.getByText("全部")).toBeTruthy();
  });

  it("应该显示总计专注时间卡片", () => {
    render(<StatsPage />);
    expect(screen.getByText("总专注时间")).toBeTruthy();
  });

  it("应该显示完成次数卡片", () => {
    render(<StatsPage />);
    expect(screen.getByText("完成次数")).toBeTruthy();
  });

  it("统计页不再渲染返回按钮（由全局导航承担）", () => {
    render(<StatsPage />);
    expect(screen.queryByRole("button", { name: /^(back|返回)$/i })).toBeNull();
  });

  it("tasks 能力关闭时不请求待办统计、不渲染待办统计卡片", async () => {
    caps.tasks = false;
    render(<StatsPage />);
    await waitFor(() => {
      expect(apiMock.getHabits).toHaveBeenCalled();
    });
    expect(screen.queryByTestId("todo-stats-card")).toBeNull();
    expect(apiMock.getTaskStats).not.toHaveBeenCalled();
    expect(apiMock.getFocusStats).not.toHaveBeenCalled();
  });

  it("没有数据时应该显示空状态", async () => {
    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabits: vi.fn().mockResolvedValue([]),
      getSessions: vi.fn().mockResolvedValue([]),
    });

    render(<StatsPage />);

    await waitFor(() => {
      expect(screen.getAllByText("暂无数据").length).toBeGreaterThan(0);
    });
  });

  it("有习惯数据时应该显示习惯筛选按钮", async () => {
    const mockHabits = [
      { id: 1, name: "背单词", color: "#6366f1" },
      { id: 2, name: "运动", color: "#22c55e" },
    ];

    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabits: vi.fn().mockResolvedValue(mockHabits),
      getSessions: vi.fn().mockResolvedValue([]),
    });

    render(<StatsPage />);

    await waitFor(() => {
      expect(screen.getByText("背单词")).toBeTruthy();
      expect(screen.getByText("运动")).toBeTruthy();
    });
  });

  it("有 session 数据时应该计算总时间", async () => {
    const mockHabits = [{ id: 1, name: "背单词", color: "#6366f1" }];
    const mockSessions = [
      { habit_id: 1, duration_seconds: 1500, date: "2024-01-15" },
      { habit_id: 1, duration_seconds: 1800, date: "2024-01-14" },
    ];

    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabits: vi.fn().mockResolvedValue(mockHabits),
      getSessions: vi.fn().mockResolvedValue(mockSessions),
    });

    render(<StatsPage />);

    await waitFor(() => {
      expect(screen.getByText(/0/)).toBeTruthy();
    });
  });

  it("饼图应该由 chart.js 渲染，且不加载 apexcharts", async () => {
    const mockHabits = [
      { id: 1, name: "背单词", color: "#6366f1" },
      { id: 2, name: "运动", color: "#22c55e" },
    ];
    const mockSessions = [
      { habit_id: 1, duration_seconds: 1500, date: "2024-01-15" },
      { habit_id: 2, duration_seconds: 900, date: "2024-01-15" },
    ];

    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabits: vi.fn().mockResolvedValue(mockHabits),
      getSessions: vi.fn().mockResolvedValue(mockSessions),
    });

    render(<StatsPage />);

    // 饼图走 chart.js 的 doughnut：实例必须在渲染后创建。
    await waitFor(() => {
      expect(
        chartJsMock.instances.some((instance) => instance.config.type === "doughnut"),
      ).toBe(true);
    });

    // 依赖收敛：apexcharts 不应被加载（mock 工厂一旦执行就把 loaded 置 true）。
    expect(apexChartsMock.loaded).toBe(false);

    // 渲染链路无异常：饼图更新失败会走 logError。
    const { logError } = await import("../utils/logger");
    expect(vi.mocked(logError)).not.toHaveBeenCalled();
  });
});
