import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/preact";
import { HabitsPage } from "../HabitsPage";

vi.mock("../utils/apiClientSingleton", () => ({
  getAPIClient: vi.fn(() => ({
    getHabitSets: vi.fn().mockResolvedValue([]),
    getHabits: vi.fn().mockResolvedValue([]),
    deleteHabitSet: vi.fn().mockResolvedValue({}),
    deleteHabit: vi.fn().mockResolvedValue({}),
  })),
}));

vi.mock("../utils/logger", () => ({
  logSuccess: vi.fn(),
  logError: vi.fn(),
}));

vi.mock("../utils/formatters", () => ({
  formatDurationShort: vi.fn((seconds: number) => {
    const hours = Math.floor(seconds / 3600);
    const mins = Math.floor((seconds % 3600) / 60);
    if (hours > 0) {
      return `${hours}h ${mins}m`;
    }
    return `${mins}m`;
  }),
}));

vi.mock("../utils/i18n", () => ({
  t: (key: string, params?: Record<string, unknown>) => {
    const translations: Record<string, string> = {
      "habit.management": "Habit Management",
      "habit.sets": "Habit Sets",
      "habit.add": "Add",
      "habit.habits_count": "habits",
      "habit.no_habits": "No habits",
      "habit.no_sets": "No habit sets",
      "habit.no_sets_desc": "Create your first habit set",
      "habit.add_habit": "Add Habit",
      "habit.confirm_delete": "Confirm Delete",
      "habit.delete_set_confirm": "Delete set {name}?",
      "habit.delete_habit_confirm": "Delete habit {name}?",
      "habit.delete_warning": "This action cannot be undone",
      "button.cancel": "Cancel",
      "button.delete": "Delete",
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

vi.mock("../components/Header", () => ({
  Header: ({ title, showBack, onBackClick, onStatsClick, onSettingsClick }: any) => (
    <div data-testid="header">
      <span data-testid="header-title">{title}</span>
      {showBack && <button onClick={onBackClick}>Back</button>}
      {onStatsClick && <button onClick={onStatsClick}>Stats</button>}
      {onSettingsClick && <button onClick={onSettingsClick}>Settings</button>}
    </div>
  ),
}));

vi.mock("../components/HabitModal", () => ({
  HabitModal: ({ isOpen, mode, editData, setId, onClose, onSuccess }: any) => {
    if (!isOpen) return null;
    return (
      <div data-testid="habit-modal">
        <span data-testid="modal-mode">{mode}</span>
        <button onClick={onClose}>Close</button>
        <button onClick={onSuccess}>Success</button>
      </div>
    );
  },
}));

describe("HabitsPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("应该渲染习惯页面", () => {
    const { container } = render(<HabitsPage />);
    expect(container.querySelector(".flex.flex-col.flex-1.bg-transparent.overflow-hidden")).toBeTruthy();
  });

  it("应该显示 Header", () => {
    render(<HabitsPage />);
    expect(screen.getByTestId("header-title")).toBeTruthy();
    expect(screen.getByTestId("header-title").textContent).toBe("Habit Management");
  });

  it("应该显示添加按钮", () => {
    render(<HabitsPage />);
    expect(screen.getByRole("button", { name: /add/i })).toBeTruthy();
  });

  it("点击添加按钮应该打开创建习惯集弹窗", async () => {
    render(<HabitsPage />);

    fireEvent.click(screen.getByRole("button", { name: /add/i }));

    await waitFor(() => {
      expect(screen.getByTestId("habit-modal")).toBeTruthy();
      expect(screen.getByTestId("modal-mode").textContent).toBe("set");
    });
  });

  it("没有习惯集时应该显示空状态", async () => {
    render(<HabitsPage />);

    await waitFor(() => {
      expect(screen.getByText("No habit sets")).toBeTruthy();
    });
  });

  it("有习惯集时应该显示习惯集列表", async () => {
    const mockSets = [
      { id: 1, name: "Morning", description: "Morning habits", color: "#6366f1", wallpaper: "" },
    ];

    const mockHabits = [
      { id: 1, set_id: 1, name: "Exercise", goal_seconds: 1800, color: "#22c55e", wallpaper: "" },
    ];

    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabitSets: vi.fn().mockResolvedValue(mockSets),
      getHabits: vi.fn().mockResolvedValue(mockHabits),
      deleteHabitSet: vi.fn().mockResolvedValue({}),
      deleteHabit: vi.fn().mockResolvedValue({}),
    });

    render(<HabitsPage />);

    await waitFor(() => {
      expect(screen.getByText("Morning")).toBeTruthy();
    });
  });

  it("点击导航到统计页面", async () => {
    const onStatsClick = vi.fn();
    render(<HabitsPage onStatsClick={onStatsClick} />);

    const statsButton = screen.getByText("Stats");
    fireEvent.click(statsButton);

    expect(onStatsClick).toHaveBeenCalled();
  });

  it("本地壁纸渲染成 44px 圆角缩略图，而不是铺满卡片", async () => {
    const mockSets = [
      { id: 1, name: "Morning", description: "", color: "#6366f1", wallpaper: "" },
    ];
    const mockHabits = [
      { id: 1, set_id: 1, name: "Exercise", goal_seconds: 1800, color: "#22c55e", wallpaper: "local:x.png" },
    ];

    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabitSets: vi.fn().mockResolvedValue(mockSets),
      getHabits: vi.fn().mockResolvedValue(mockHabits),
      deleteHabitSet: vi.fn().mockResolvedValue({}),
      deleteHabit: vi.fn().mockResolvedValue({}),
    });

    const { container } = render(<HabitsPage />);

    await waitFor(() => {
      expect(screen.getByText("Morning")).toBeTruthy();
    });

    fireEvent.click(screen.getByText("Morning"));

    await waitFor(() => {
      const img = container.querySelector('img[src="/api/wallpapers/x.png"]');
      expect(img).toBeTruthy();
      expect(img!.className).toContain("w-11");
      expect(img!.className).toContain("h-11");
      expect(img!.className).toContain("rounded-lg");
      expect(img!.className).toContain("object-cover");
      // 关键回归：不再是绝对定位铺满，因此不会压住习惯名
      expect(img!.className).not.toContain("absolute");
      // 缩略图与文字（颜色圆点）之间要有间距，卡片容器用 gap-3
      const card = img!.closest('[data-testid="habit-item"]');
      expect(card).toBeTruthy();
      expect(card!.className).toContain("gap-3");
    });
  });

  it("壁纸 URL 变化后失败态重置，显示新缩略图", async () => {
    const mockSets = [
      { id: 1, name: "Morning", description: "", color: "#6366f1", wallpaper: "" },
    ];
    let wallpaper = "local:x.png";

    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabitSets: vi.fn().mockResolvedValue(mockSets),
      getHabits: vi.fn().mockImplementation(() =>
        Promise.resolve([
          { id: 1, set_id: 1, name: "Exercise", goal_seconds: 1800, color: "#22c55e", wallpaper },
        ])
      ),
      deleteHabitSet: vi.fn().mockResolvedValue({}),
      deleteHabit: vi.fn().mockResolvedValue({}),
    });

    const { container } = render(<HabitsPage />);

    await waitFor(() => {
      expect(screen.getByText("Morning")).toBeTruthy();
    });

    fireEvent.click(screen.getByText("Morning"));

    const img = await waitFor(() => {
      const el = container.querySelector('img[src="/api/wallpapers/x.png"]');
      expect(el).toBeTruthy();
      return el as HTMLImageElement;
    });

    fireEvent.error(img);

    await waitFor(() => {
      expect(screen.getByTestId("habit-card-fallback")).toBeTruthy();
    });

    // 编辑壁纸后重新加载：同一张习惯卡（同 id）拿到新 URL，失败态必须重置
    wallpaper = "local:y.png";
    fireEvent.click(container.querySelector('[data-testid="create-habit"]') as HTMLElement);
    await waitFor(() => {
      expect(screen.getByTestId("habit-modal")).toBeTruthy();
    });
    fireEvent.click(screen.getByText("Success"));

    await waitFor(() => {
      const next = container.querySelector('img[src="/api/wallpapers/y.png"]');
      expect(next).toBeTruthy();
    });
    expect(screen.queryByTestId("habit-card-fallback")).toBeNull();
  });

  it("壁纸是渐变时只渲染卡片背景，不渲染缩略图", async () => {
    const mockSets = [
      { id: 1, name: "Morning", description: "", color: "#6366f1", wallpaper: "" },
    ];
    const mockHabits = [
      {
        id: 1,
        set_id: 1,
        name: "Exercise",
        goal_seconds: 1800,
        color: "#22c55e",
        wallpaper: "linear-gradient(135deg,#111,#222)",
      },
    ];

    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabitSets: vi.fn().mockResolvedValue(mockSets),
      getHabits: vi.fn().mockResolvedValue(mockHabits),
      deleteHabitSet: vi.fn().mockResolvedValue({}),
      deleteHabit: vi.fn().mockResolvedValue({}),
    });

    const { container } = render(<HabitsPage />);

    await waitFor(() => {
      expect(screen.getByText("Morning")).toBeTruthy();
    });

    fireEvent.click(screen.getByText("Morning"));

    await waitFor(() => {
      const card = container.querySelector('[data-testid="habit-item"]');
      expect(card).toBeTruthy();
    });
    // 渐变壁纸由卡片背景样式处理，不该出现任何图片元素
    expect(container.querySelector('[data-testid="habit-thumb"]')).toBeNull();
    expect(container.querySelector("img")).toBeNull();
  });

  it("壁纸加载失败时回退成 44px 渐变方块，且 img 消失", async () => {
    const mockSets = [
      { id: 1, name: "Morning", description: "", color: "#6366f1", wallpaper: "" },
    ];
    const mockHabits = [
      { id: 1, set_id: 1, name: "Exercise", goal_seconds: 1800, color: "#22c55e", wallpaper: "local:x.png" },
    ];

    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabitSets: vi.fn().mockResolvedValue(mockSets),
      getHabits: vi.fn().mockResolvedValue(mockHabits),
      deleteHabitSet: vi.fn().mockResolvedValue({}),
      deleteHabit: vi.fn().mockResolvedValue({}),
    });

    const { container } = render(<HabitsPage />);

    await waitFor(() => {
      expect(screen.getByText("Morning")).toBeTruthy();
    });

    fireEvent.click(screen.getByText("Morning"));

    const img = await waitFor(() => {
      const el = container.querySelector('img[src="/api/wallpapers/x.png"]');
      expect(el).toBeTruthy();
      return el as HTMLImageElement;
    });

    fireEvent.error(img);

    await waitFor(() => {
      const fallback = screen.getByTestId("habit-card-fallback");
      expect(fallback.className).toContain("w-11");
      expect(fallback.className).toContain("h-11");
    });
    expect(container.querySelector("img")).toBeNull();
  });

  it("白名单内的外部 URL 壁纸渲染成缩略图", async () => {
    const mockSets = [
      { id: 1, name: "Morning", description: "", color: "#6366f1", wallpaper: "" },
    ];
    const mockHabits = [
      {
        id: 1,
        set_id: 1,
        name: "Exercise",
        goal_seconds: 1800,
        color: "#22c55e",
        wallpaper: "https://picsum.photos/200",
      },
    ];

    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabitSets: vi.fn().mockResolvedValue(mockSets),
      getHabits: vi.fn().mockResolvedValue(mockHabits),
      deleteHabitSet: vi.fn().mockResolvedValue({}),
      deleteHabit: vi.fn().mockResolvedValue({}),
    });

    const { container } = render(<HabitsPage />);

    await waitFor(() => {
      expect(screen.getByText("Morning")).toBeTruthy();
    });

    fireEvent.click(screen.getByText("Morning"));

    await waitFor(() => {
      const thumb = container.querySelector('[data-testid="habit-thumb"]');
      expect(thumb).toBeTruthy();
      expect(thumb!.getAttribute("src")).toBe("https://picsum.photos/200");
    });
  });

  it("白名单外的外部 URL 壁纸不渲染缩略图", async () => {
    const mockSets = [
      { id: 1, name: "Morning", description: "", color: "#6366f1", wallpaper: "" },
    ];
    const mockHabits = [
      {
        id: 1,
        set_id: 1,
        name: "Exercise",
        goal_seconds: 1800,
        color: "#22c55e",
        wallpaper: "https://evil.example.com/x.png",
      },
    ];

    const { getAPIClient } = await import("../utils/apiClientSingleton");
    vi.mocked(getAPIClient).mockReturnValue({
      getHabitSets: vi.fn().mockResolvedValue(mockSets),
      getHabits: vi.fn().mockResolvedValue(mockHabits),
      deleteHabitSet: vi.fn().mockResolvedValue({}),
      deleteHabit: vi.fn().mockResolvedValue({}),
    });

    const { container } = render(<HabitsPage />);

    await waitFor(() => {
      expect(screen.getByText("Morning")).toBeTruthy();
    });

    fireEvent.click(screen.getByText("Morning"));

    await waitFor(() => {
      expect(container.querySelector('[data-testid="habit-item"]')).toBeTruthy();
    });
    expect(container.querySelector('[data-testid="habit-thumb"]')).toBeNull();
  });

  it("点击导航到设置页面", async () => {
    const onSettingsClick = vi.fn();
    render(<HabitsPage onSettingsClick={onSettingsClick} />);

    const settingsButton = screen.getByText("Settings");
    fireEvent.click(settingsButton);

    expect(onSettingsClick).toHaveBeenCalled();
  });

  it("顶栏不再显示返回按钮", () => {
    render(<HabitsPage onStatsClick={vi.fn()} onSettingsClick={vi.fn()} />);
    expect(screen.queryByText("Back")).toBeNull();
  });
});