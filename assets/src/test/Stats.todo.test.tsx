import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/preact";

const mocks = vi.hoisted(() => ({
  client: {
    getHabits: vi.fn(),
    getSessions: vi.fn(),
    getTaskStats: vi.fn(),
    getFocusStats: vi.fn(),
  },
}));

vi.mock("../utils/apiClientSingleton", () => ({
  getAPIClient: () => mocks.client,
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
      "stats.todo_section": "待办统计",
      "stats.task_created": "新建任务",
      "stats.task_completed": "完成任务",
      "stats.task_overdue_open": "逾期未完成",
      "stats.by_project": "按项目",
      "stats.by_tag": "按标签",
      "stats.focus_by_task": "按任务专注时长",
      "stats.completed_open": "完成 {completed} · 未完成 {open}",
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

vi.mock("chart.js", () => {
  function ChartMock(this: Record<string, any>, canvas: unknown, config: Record<string, any>) {
    this.canvas = canvas;
    this.config = config;
    this.data = config.data;
    this.options = config.options;
    this.update = vi.fn();
    this.destroy = vi.fn();
  }
  ChartMock.register = vi.fn();
  return { Chart: ChartMock, registerables: [] as unknown[] };
});

import { StatsPage } from "../Stats";

describe("StatsPage 待办统计", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.client.getHabits.mockResolvedValue([]);
    mocks.client.getSessions.mockResolvedValue([]);
    mocks.client.getTaskStats.mockResolvedValue({
      created: 12,
      completed: 7,
      overdue_open: 3,
      completion_by_day: [],
      by_project: [{ project_id: 1, name: "工作", completed: 4, open: 2 }],
      by_tag: [{ tag_id: 2, name: "紧急", completed: 1, open: 1 }],
    });
    mocks.client.getFocusStats.mockResolvedValue({
      total_seconds: 3600,
      entries: [
        { key: "1", label: "写周报", seconds: 1800 },
        { key: "unassigned", label: "未关联", seconds: 1800 },
      ],
    });
  });

  it("渲染待办统计数字与项目名", async () => {
    render(<StatsPage onBackClick={vi.fn()} />);

    await waitFor(() => {
      expect(mocks.client.getTaskStats).toHaveBeenCalled();
      expect(screen.getByTestId("todo-stat-created").textContent).toContain("12");
    });

    expect(screen.getByTestId("todo-stat-completed").textContent).toContain("7");
    expect(screen.getByTestId("todo-stat-overdue").textContent).toContain("3");
    expect(screen.getByTestId("todo-stats-projects").textContent).toContain("工作");
    expect(screen.getByTestId("todo-stats-tags").textContent).toContain("紧急");
    expect(screen.getByTestId("todo-stats-focus").textContent).toContain("写周报");
  });

  it("向统计接口带上时间范围参数", async () => {
    render(<StatsPage onBackClick={vi.fn()} />);

    await waitFor(() => {
      expect(mocks.client.getTaskStats).toHaveBeenCalledWith(
        expect.objectContaining({ from: expect.any(String), to: "2024-01-15" }),
      );
      expect(mocks.client.getFocusStats).toHaveBeenCalledWith(
        expect.objectContaining({
          from: expect.any(String),
          to: "2024-01-15",
          group_by: "task",
        }),
      );
    });
  });
});
