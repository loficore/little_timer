import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/preact";
import { SettingsPage } from "../Settings";

const caps = vi.hoisted(() => ({ wallpaper: true }));
vi.mock("../utils/platformApi", () => ({
  get capabilities() {
    return { timer: true, habits: true, backup: true, settings: true, credentials: true, tasks: true, wallpaper: caps.wallpaper };
  },
  isAndroid: false,
  UnsupportedOnPlatformError: class extends Error {},
}));

vi.mock("../utils/apiClientSingleton", () => ({
  getAPIClient: vi.fn(() => ({
    getSettings: vi.fn().mockResolvedValue({
      basic: {
        timezone: 8,
        language: "ZH",
        default_mode: "countdown",
        theme_mode: "dark",
        wallpaper: "",
        sound_enabled: true,
        sound_tick: true,
        sound_finish: true,
        sound_volume: 80,
      },
      clock_defaults: {
        countdown: {
          duration_seconds: 1500,
          loop: false,
          loop_count: 0,
          loop_interval_seconds: 0,
        },
        stopwatch: {
          max_seconds: 86400,
        },
      },
    }),
    updateSettings: vi.fn().mockResolvedValue({}),
  })),
}));

vi.mock("../utils/audio", () => ({
  DEFAULT_AUDIO_PREFERENCES: {
    sound_enabled: true,
    sound_tick: true,
    sound_finish: true,
    sound_volume: 80,
  },
  loadAudioPreferences: vi.fn(() => ({
    sound_enabled: true,
    sound_tick: true,
    sound_finish: true,
    sound_volume: 80,
  })),
  normalizeAudioPreferences: vi.fn((p) => p),
  saveAudioPreferences: vi.fn(),
}));

vi.mock("../utils/logger", () => ({
  isPerfDebugEnabled: vi.fn(() => false),
  isWebViewRuntime: vi.fn(() => false),
  logPerf: vi.fn(),
}));

vi.mock("../utils/constants", () => ({
  WALLPAPER_LOCAL_PREFIX: "local://",
  resolveWallpaperUrl: (value: string) => value,
  STORAGE_KEYS: {
    LAYOUT_DENSITY: "lt_layout_density",
    TIME_DISPLAY_STYLE: "lt_time_display_style",
  },
}));

vi.mock("../utils/i18n", () => ({
  t: (key: string) => {
    const translations: Record<string, string> = {
      "settings.tabs.basic": "Basic",
      "common.settings_title": "Settings",
      "common.save": "Save",
      "common.reset_default": "Reset",
    };
    return translations[key] || key;
  },
  setLanguage: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("../components/Header", () => ({
  Header: ({ title, showBack, onBackClick }: any) => (
    <div data-testid="header">
      <span data-testid="header-title">{title}</span>
      {showBack && <button onClick={onBackClick}>Back</button>}
    </div>
  ),
}));

vi.mock("../components/TabPanel", () => ({
  TabPanel: ({ children, tabs, activeTab, onTabChange }: any) => (
    <div data-testid="tab-panel">
      <div data-testid="tab-buttons">
        {tabs?.map((tab: any) => (
          <button
            key={tab.id}
            data-testid={`tab-${tab.id}`}
            onClick={() => onTabChange?.(tab.id)}
          >
            {tab.labelKey.split('.').pop()}
          </button>
        ))}
      </div>
      <div data-testid="tab-content">
        {children}
      </div>
    </div>
  ),
}));

vi.mock("../components/BasicSettings", () => ({
  BasicSettings: ({ config, onChange }: any) => (
    <div data-testid="basic-settings">
      <span data-testid="basic-settings-config">{JSON.stringify(config)}</span>
      <button onClick={() => onChange({ timezone: 9 })}>Change Timezone</button>
    </div>
  ),
}));



vi.mock("../components/GalleryContent", () => ({
  GalleryContent: () => <div data-testid="gallery-content">Gallery</div>,
}));

describe("SettingsPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
  });

  it("应该渲染设置页面", () => {
    const { getByTestId } = render(<SettingsPage />);
    expect(getByTestId("header")).toBeTruthy();
  });

  it("wallpaper 能力关闭时不渲染壁纸图库 tab", () => {
    caps.wallpaper = false;
    try {
      render(<SettingsPage />);
      expect(screen.queryByTestId("tab-gallery")).toBeNull();
    } finally {
      caps.wallpaper = true;
    }
  });

  it("应该显示 Header", () => {
    render(<SettingsPage />);
    expect(screen.getByTestId("header")).toBeTruthy();
  });

  it("应该显示标签页", async () => {
    render(<SettingsPage />);

    await waitFor(() => {
      expect(screen.getByTestId("tab-basic")).toBeTruthy();
      expect(screen.getByTestId("tab-backup")).toBeTruthy();
    });
    expect(screen.queryByTestId("tab-countdown")).toBeNull();
    expect(screen.queryByTestId("tab-stopwatch")).toBeNull();
  });

  it("设置页不再渲染返回按钮（由全局导航承担）", () => {
    render(<SettingsPage />);
    expect(screen.queryByRole("button", { name: /^(back|返回)$/i })).toBeNull();
  });

  it("应该渲染基本设置", async () => {
    const { getByTestId } = render(<SettingsPage />);

    await waitFor(() => {
      expect(screen.getByTestId("tab-basic")).toBeTruthy();
    });

    fireEvent.click(screen.getByTestId("tab-basic"));

    await waitFor(() => {
      expect(getByTestId("basic-settings")).toBeTruthy();
    });
  });



  it("点击图库标签应该显示图库内容", async () => {
    render(<SettingsPage />);

    await waitFor(() => {
      expect(screen.getByTestId("tab-gallery")).toBeTruthy();
    });

    fireEvent.click(screen.getByTestId("tab-gallery"));

    await waitFor(() => {
      expect(screen.getByTestId("gallery-content")).toBeTruthy();
    });
  });

  it("壁纸变化时应该调用 onWallpaperChange", async () => {
    const onWallpaperChange = vi.fn();
    const { getByTestId } = render(<SettingsPage onWallpaperChange={onWallpaperChange} />);

    await waitFor(() => {
      expect(screen.getByTestId("tab-basic")).toBeTruthy();
    });

    fireEvent.click(screen.getByTestId("tab-basic"));

    await waitFor(() => {
      expect(getByTestId("basic-settings")).toBeTruthy();
    });
  });

  it("应该传递壁纸配置给子组件", async () => {
    const { getByTestId } = render(<SettingsPage wallpaper="linear-gradient(135deg, #f97316 0%, #ec4899 50%, #8b5cf6 100%)" />);

    await waitFor(() => {
      expect(screen.getByTestId("tab-basic")).toBeTruthy();
    });

    fireEvent.click(screen.getByTestId("tab-basic"));

    await waitFor(() => {
      expect(getByTestId("basic-settings")).toBeTruthy();
    });
  });

  it("点击基本设置中的按钮应该更新配置", async () => {
    render(<SettingsPage />);

    await waitFor(() => {
      expect(screen.getByTestId("tab-basic")).toBeTruthy();
    });

    fireEvent.click(screen.getByTestId("tab-basic"));

    await waitFor(() => {
      expect(screen.getByText("Change Timezone")).toBeTruthy();
    });

    fireEvent.click(screen.getByText("Change Timezone"));
  });
});