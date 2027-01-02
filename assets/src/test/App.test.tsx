import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor, cleanup, within } from "@testing-library/preact";
import type { ComponentChildren } from "preact";
import type { PlatformCapabilities } from "../utils/platformApi";
import { resolveWallpaperUrl } from "../utils/constants";
import { App } from "../App";

const mocks = vi.hoisted(() => ({
  showToastMock: vi.fn(),
  serverWallpaper: "",
  capabilities: {
    timer: true,
    habits: true,
    backup: true,
    settings: true,
    tasks: true,
    credentials: true,
    wallpaper: true,
  } as PlatformCapabilities,
}));

vi.mock("../utils/platformApi", () => ({
  get capabilities() {
    return mocks.capabilities;
  },
}));

vi.mock("../utils/apiClientSingleton", () => ({
  get capabilities() {
    return mocks.capabilities;
  },
  getAPIClient: vi.fn(() => ({
    getSettings: vi.fn().mockImplementation(() =>
      Promise.resolve({
        basic: {
          theme_mode: "dark",
          wallpaper: mocks.serverWallpaper,
        },
      })
    ),
  })),
}));

vi.mock("../utils/logger", () => ({
  getFrontendLogLevel: vi.fn(() => "info"),
  isPerfDebugEnabled: vi.fn(() => false),
  isWebViewRuntime: vi.fn(() => false),
  logError: vi.fn(),
  logLifecycle: vi.fn(),
  logPerf: vi.fn(),
}));

vi.mock("../utils/constants", () => ({
  WALLPAPER_FALLBACK_GRADIENT: "linear-gradient(135deg, #1a1a2e 0%, #16213e 100%)",
  STORAGE_KEYS: {
    WALLPAPER: "lt_wallpaper",
    WALLPAPER_DEBUG: "lt_wallpaper_debug",
  },
  resolveWallpaperUrl: vi.fn((value: string) =>
    value.startsWith("local:") ? `/api/wallpapers/${value.slice("local:".length)}` : value
  ),
}));

vi.mock("../components/Sidebar", () => ({
  Sidebar: ({ currentPage, onNavigate }: { currentPage: string; onNavigate: (p: string) => void }) => (
    <div data-testid="sidebar">
      <button onClick={() => onNavigate("timer")}>Timer</button>
      <button onClick={() => onNavigate("habits")}>Habits</button>
      <button onClick={() => onNavigate("stats")}>Stats</button>
      <button onClick={() => onNavigate("settings")}>Settings</button>
      <span data-testid="current-page">{currentPage}</span>
    </div>
  ),
}));

vi.mock("../TimerPage", () => ({
  TimerPage: ({ onHabitsClick }: { onHabitsClick?: () => void }) => (
    <div data-testid="timer-page">
      <button onClick={onHabitsClick}>Go to Habits</button>
    </div>
  ),
}));

vi.mock("../HabitsPage", () => ({
  HabitsPage: ({ onStatsClick, onSettingsClick }: { onStatsClick?: () => void; onSettingsClick?: () => void }) => (
    <div data-testid="habits-page">
      <button onClick={onStatsClick}>Go to Stats</button>
      <button onClick={onSettingsClick}>Go to Settings</button>
    </div>
  ),
}));

vi.mock("../TasksPage", () => ({
  TasksPage: () => <div data-testid="tasks-page">Tasks</div>,
}));

vi.mock("../Stats", () => ({
  StatsPage: ({ onBackClick }: { onBackClick?: () => void }) => (
    <div data-testid="stats-page">
      <button onClick={onBackClick}>Back</button>
    </div>
  ),
}));

vi.mock("../Settings", () => ({
  SettingsPage: ({ onBackClick }: { onBackClick?: () => void }) => (
    <div data-testid="settings-page">
      <button onClick={onBackClick}>Back</button>
    </div>
  ),
}));

vi.mock("../components/ErrorBoundary", () => ({
  ErrorBoundary: ({ children, onError }: { children: ComponentChildren; onError?: (error: Error) => void }) => (
    <div data-testid="error-boundary">
      <button type="button" onClick={() => onError?.(new Error("boom"))}>trigger-error</button>
      {children}
    </div>
  ),
}));

vi.mock("../components/common/Toast", () => ({
  ToastContainer: () => <div data-testid="toast-container" />,
  showToast: mocks.showToastMock,
}));

describe("App", () => {
  type ImageStub = {
    onload: (() => void) | null;
    onerror: (() => void) | null;
    src: string;
  };
  let imageInstances: ImageStub[];

  const installImageStub = () => {
    imageInstances = [];
    vi.stubGlobal("Image", class {
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      src = "";
      constructor() {
        imageInstances.push(this);
      }
    });
  };

  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    installImageStub();
    document.documentElement.removeAttribute("style");
    mocks.capabilities = {
      timer: true,
      habits: true,
      backup: true,
      settings: true,
      tasks: true,
      credentials: true,
      wallpaper: true,
    };
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("应该渲染 App 组件", () => {
    const { getByTestId } = render(<App />);
    expect(getByTestId("sidebar")).toBeTruthy();
  });

  it("默认应该显示计时页面", () => {
    const { getByTestId } = render(<App />);
    expect(getByTestId("timer-page")).toBeTruthy();
  });

  it("应该显示底部导航", () => {
    render(<App />);
    expect(screen.getByTestId("bottom-nav")).toBeTruthy();
  });

  it("底栏承载五个一级入口，顶部工具条已删除", () => {
    render(<App />);
    const nav = screen.getByTestId("bottom-nav");
    for (const id of ["nav-timer", "nav-habits", "nav-tasks", "nav-stats", "nav-settings"]) {
      expect(within(nav).getByTestId(id)).toBeTruthy();
    }
    expect(document.querySelector(".my-topbar-utility")).toBeNull();
  });

  it("tasks 能力关闭时底栏仍有统计与设置、无待办", () => {
    mocks.capabilities = { ...mocks.capabilities, tasks: false };
    render(<App />);
    const nav = screen.getByTestId("bottom-nav");
    expect(within(nav).queryByTestId("nav-tasks")).toBeNull();
    expect(within(nav).getByTestId("nav-stats")).toBeTruthy();
    expect(within(nav).getByTestId("nav-settings")).toBeTruthy();
  });

  it("点击导航到习惯页面", async () => {
    const { getByTestId } = render(<App />);

    const habitsButton = screen.getByTestId("nav-habits");
    fireEvent.click(habitsButton);

    await waitFor(() => {
      expect(getByTestId("habits-page")).toBeTruthy();
    });
  });

  it("点击导航到设置页面", async () => {
    render(<App />);

    const settingsButton = screen.getByTestId("nav-settings");
    fireEvent.click(settingsButton);

    await waitFor(() => {
      expect(screen.getByTestId("settings-page")).toBeTruthy();
    });
  });

  it("点击导航到统计页面", async () => {
    render(<App />);

    const statsButton = screen.getByTestId("nav-stats");
    fireEvent.click(statsButton);

    await waitFor(() => {
      expect(screen.getByTestId("stats-page")).toBeTruthy();
    });
  });

  it("从设置页面返回应该显示计时页面", async () => {
    render(<App />);

    fireEvent.click(screen.getByTestId("nav-settings"));
    await waitFor(() => {
      expect(screen.getByTestId("settings-page")).toBeTruthy();
    });

    const backButton = screen.getByText("Back");
    fireEvent.click(backButton);

    await waitFor(() => {
      expect(screen.getByTestId("timer-page")).toBeTruthy();
    });
  });

  it("navigateTo 函数应该正确更新页面", async () => {
    const { getByTestId, rerender } = render(<App />);

    expect(getByTestId("current-page").textContent).toBe("timer");

    fireEvent.click(screen.getByText("Habits"));
    await waitFor(() => {
      expect(getByTestId("current-page").textContent).toBe("habits");
    });
  });

  it("TimerPage 的 onHabitsClick 应该导航到习惯页面", async () => {
    render(<App />);

    const goToHabitsButton = screen.getByText("Go to Habits");
    fireEvent.click(goToHabitsButton);

    await waitFor(() => {
      expect(screen.getByTestId("habits-page")).toBeTruthy();
    });
  });

  it("错误消息变化时应发出错误 toast，重复相同消息不重复发 toast", async () => {
    render(<App />);

    fireEvent.click(screen.getByText("trigger-error"));

    await waitFor(() => {
      expect(mocks.showToastMock).toHaveBeenCalledWith("boom", "error");
    });

    fireEvent.click(screen.getByText("trigger-error"));

    expect(mocks.showToastMock).toHaveBeenCalledTimes(1);
  });

  it("HabitsPage 的 onSettingsClick 应该导航到设置页面", async () => {
    render(<App />);

    fireEvent.click(screen.getByTestId("nav-habits"));
    await waitFor(() => {
      expect(screen.getByTestId("habits-page")).toBeTruthy();
    });

    const goToSettingsButton = screen.getByText("Go to Settings");
    fireEvent.click(goToSettingsButton);

    await waitFor(() => {
      expect(screen.getByTestId("settings-page")).toBeTruthy();
    });
  });

  describe("平台能力", () => {
    it("默认停在计时页", () => {
      render(<App />);

      expect(screen.getByTestId("current-page").textContent).toBe("timer");
    });

    it("底栏不再提供计划入口", () => {
      render(<App />);

      expect(screen.queryByTestId("nav-plan")).toBeNull();
      // 其余入口照常。
      expect(screen.getByTestId("nav-timer")).toBeTruthy();
      expect(screen.getByTestId("nav-habits")).toBeTruthy();
      expect(screen.getByTestId("nav-tasks")).toBeTruthy();
      expect(screen.getByTestId("nav-stats")).toBeTruthy();
      expect(screen.getByTestId("nav-settings")).toBeTruthy();
    });

    it("当前页能力被收回时回退到计时页", async () => {
      const { rerender } = render(<App />);

      fireEvent.click(screen.getByTestId("nav-tasks"));
      await waitFor(() => {
        expect(screen.getByTestId("current-page").textContent).toBe("tasks");
      });

      // 能力在会话中被收回（例如热更新到受限构建）：不应继续渲染待办页。
      // 用 rerender 保留组件状态（rawPage 仍是 tasks）—— 换一次全新 render
      // 会让 App 重置回 timer，那样即使没有守卫断言也照样通过。
      mocks.capabilities = { ...mocks.capabilities, tasks: false };
      rerender(<App />);

      expect(screen.getByTestId("current-page").textContent).toBe("timer");
      expect(screen.queryByTestId("tasks-page")).toBeNull();
    });
  });

  describe("全局壁纸图片背景", () => {
    const GRADIENT = "linear-gradient(135deg, #ff0000 0%, #0000ff 100%)";
    // 测试环境不加载 base.css，手动注入主题色变量，模拟浏览器解析 --bg-primary。
    const FALLBACK_BG = "#121212";
    const FALLBACK_BG_RESOLVED = "rgb(18, 18, 18)";

    // 每个测试都用新组件渲染：壁纸设置经由 getSettings 异步加载
    const renderWithWallpaper = async (wp: string) => {
      document.documentElement.style.setProperty("--bg-primary", FALLBACK_BG);
      mocks.serverWallpaper = wp;
      render(<App />);
      await waitFor(() => {
        expect(document.documentElement.style.backgroundImage).toBeDefined();
      });
    };

    it("图片壁纸直接应用，不做 new Image() 预探测", async () => {
      await renderWithWallpaper("local:photo.jpg");

      await waitFor(() => {
        expect(vi.mocked(resolveWallpaperUrl)).toHaveBeenCalledWith(
          "local:photo.jpg"
        );
      });
      // jsdom 的 CSS 解析器不支持多层/渐变 background-image（会整体丢弃），
      // 所以这里不断言 backgroundImage 的值；改为断言关键可观察行为。
      expect(document.documentElement.style.backgroundSize).toBe("cover");
      expect(document.documentElement.style.backgroundPosition).toBe("center");
      // 整页不滚动，attachment 用 scroll（少一层合成）。
      expect(document.documentElement.style.backgroundAttachment).toBe("scroll");
      // 兜底底色走 CSS 类（html.has-wallpaper），切主题时即时跟随，不锁死旧主题色。
      expect(document.documentElement.classList.contains("has-wallpaper")).toBe(true);
      // 不再有探测用的 Image 实例。
      expect(imageInstances.length).toBe(0);
    });

    it("图片壁纸不再有「探测失败 → 回退渐变」分支，兜底由背景层承担", async () => {
      await renderWithWallpaper("local:broken.jpg");

      await waitFor(() => {
        expect(vi.mocked(resolveWallpaperUrl)).toHaveBeenCalledWith(
          "local:broken.jpg"
        );
      });
      expect(document.documentElement.classList.contains("has-wallpaper")).toBe(true);
      expect(document.documentElement.style.backgroundAttachment).toBe("scroll");
      expect(imageInstances.length).toBe(0);
    });

    it("渐变/纯色壁纸不探测，直接应用", async () => {
      await renderWithWallpaper(GRADIENT);

      await waitFor(() => {
        expect(localStorage.setItem).toHaveBeenCalledWith("global_wallpaper", GRADIENT);
      });
      expect(imageInstances.length).toBe(0);
      expect(document.documentElement.style.backgroundImage).toBe("");
      expect(document.documentElement.style.backgroundSize).toBe("");
    });

    it("没有探测缓存：重新渲染直接再次应用背景", async () => {
      await renderWithWallpaper("local:cached.jpg");

      await waitFor(() => {
        expect(vi.mocked(resolveWallpaperUrl)).toHaveBeenCalledWith(
          "local:cached.jpg"
        );
      });

      cleanup();
      vi.mocked(resolveWallpaperUrl).mockClear();
      mocks.serverWallpaper = "local:cached.jpg";
      render(<App />);
      await waitFor(() => {
        expect(vi.mocked(resolveWallpaperUrl)).toHaveBeenCalledWith(
          "local:cached.jpg"
        );
      });
      expect(imageInstances.length).toBe(0);
    });
  });
});
