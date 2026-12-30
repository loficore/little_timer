import { useState, useEffect, useCallback, useRef } from "preact/hooks";
import { Sidebar } from "./components/Sidebar";
import { TimerPage } from "./TimerPage";
import { HabitsPage } from "./HabitsPage";
import { SettingsPage } from "./Settings.tsx";
import { StatsPage } from "./Stats.tsx";
import { TasksPage } from "./TasksPage";
import { PlanPage } from "./PlanPage";
import { ErrorBoundary } from "./components/ErrorBoundary";
import { ToastContainer, showToast } from "./components/common/Toast";
import { KeystoreUnlockModal } from "./components/settings/KeystoreUnlockModal";
import { getFrontendLogLevel, isPerfDebugEnabled, isWebViewRuntime, logError, logLifecycle, logPerf } from "./utils/logger";
import { useAppSettings, logWallpaperDebug } from "./hooks/useAppSettings";
import { useCredentialStatus } from "./hooks/useCredentialStatus";
import { resolveWallpaperUrl, WALLPAPER_FALLBACK_GRADIENT } from "./utils/constants";
import { t } from "./utils/i18n";
import { capabilities, type PlatformCapabilities } from "./utils/platformApi";
import { TimerIconComponent, HabitsIconComponent, ChartIcon, SettingsIcon, CalendarIcon, CheckIconComponent } from "./utils/icons";

type Page = "timer" | "habits" | "tasks" | "plan" | "stats" | "settings";

/**
 * 页面 → 能力字段。当前页能力被收回时回退 timer，避免渲染不可用的页面。
 */
const PAGE_CAPABILITY: Record<Page, keyof PlatformCapabilities> = {
  timer: "timer",
  habits: "habits",
  tasks: "tasks",
  plan: "schedule",
  stats: "habits",
  settings: "settings",
};

const formatUnknownError = (value: unknown): string => {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean" || typeof value === "bigint") return `${value}`;
  if (value instanceof Error) return value.message;
  if (value && typeof value === "object") {
    try {
      return JSON.stringify(value);
    } catch {
      return "[无法序列化的错误对象]";
    }
  }
  return "未知错误";
};

/**
 * 应用根组件：页面路由、全局错误提示与全局壁纸应用。
 */
export const App = () => {
  const [rawPage, setPage] = useState<Page>("timer");
  // 当前页能力被收回时回退到计时页：不在受限平台上渲染不可用的页面。
  const page: Page = capabilities[PAGE_CAPABILITY[rawPage]] ? rawPage : "timer";
  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const { settings, normalizeWallpaper, updateSettings } = useAppSettings();
  // 启动即检查系统密钥环是否锁定，锁定则在任意页面弹出解锁引导。
  const {
    status: credentialStatus,
    unlocking: credentialUnlocking,
    error: credentialUnlockError,
    unlock: unlockCredentials,
  } = useCredentialStatus();
  const previousErrorToastRef = useRef<string | null>(null);

  const navigateTo = (newPage: Page) => {
    setPage(newPage);
  };

  const globalWallpaper = settings.wallpaper;

  useEffect(() => {
    if (typeof window === "undefined") return;

    logLifecycle("应用初始化");
    logLifecycle(`日志配置: level=${getFrontendLogLevel()} perf=${isPerfDebugEnabled() ? "on" : "off"}`);
    logPerf("App.perfDebug.status", {
      enabled: isPerfDebugEnabled(),
      hint: "URL 参数 debugPerf=1&logLevel=debug 或 localStorage 键 lt_debug_perf=1, lt_log_level=debug",
    });

    window.onerror = (message, _source, _lineno, _colno, error) => {
      const text = formatUnknownError(message);
      logError(`全局错误: ${text}`, error);
      setErrorMessage(text);
      return false;
    };

    window.onunhandledrejection = (event) => {
      const reasonText = formatUnknownError(event.reason);
      const reasonError = event.reason instanceof Error ? event.reason : undefined;
      logError(`未处理的 Promise 拒绝: ${reasonText}`, reasonError);
      setErrorMessage(reasonText);
    };

    logLifecycle("WebView 已渲染完成");
  }, []);

  useEffect(() => {
    if (typeof document === "undefined") return;

    const html = document.documentElement;
    const isStatsWebViewLite = isWebViewRuntime() && page === "stats";

    html.classList.toggle("webview-stats-lite", isStatsWebViewLite);

    return () => {
      html.classList.remove("webview-stats-lite");
    };
  }, [page]);

  useEffect(() => {
    const wp = settings.wallpaper;
    const html = document.documentElement;

    if (!wp) {
      html.style.background = "";
      html.style.backgroundColor = "";
      html.style.backgroundImage = "";
      html.style.backgroundSize = "";
      html.style.backgroundPosition = "";
      html.style.backgroundAttachment = "";
      return;
    }

    if (wp.startsWith("linear") || wp.startsWith("#")) {
      html.style.backgroundImage = "";
      html.style.background = wp;
      try {
        localStorage.setItem("global_wallpaper", wp);
      } catch {
      }
      return;
    }

    // 图片壁纸：直接设 background-image，不再用 new Image() 预探测一遍
    // （那次探测会额外解码一份位图）。两层背景：图片在上、回退渐变在下 ——
    // 图片 404 时由渐变层兜底（不会出现白屏/闪黑），background-color 再兜
    // 一层底色。整页不滚动，attachment 用 scroll 即少一层合成。
    const imgUrl = resolveWallpaperUrl(wp);
    // 兜底底色取当前主题的 --bg-primary（浏览器里解析成具体色值）；解析不到
    // 时退回 var() 引用，交给样式表兜。
    const fallbackColor = getComputedStyle(html)
      .getPropertyValue("--bg-primary")
      .trim();
    html.style.background = "";
    html.style.backgroundColor = fallbackColor || "var(--bg-primary)";
    html.style.backgroundImage = `url(${imgUrl}), ${WALLPAPER_FALLBACK_GRADIENT}`;
    html.style.backgroundSize = "cover";
    html.style.backgroundPosition = "center";
    html.style.backgroundAttachment = "scroll";
    try {
      localStorage.setItem("global_wallpaper", wp);
    } catch {
    }
  }, [settings.wallpaper]);

  const handleWallpaperChange = useCallback((wallpaper: string) => {
    const normalized = normalizeWallpaper(wallpaper);
    logWallpaperDebug("updateGlobalWallpaper", {
      source: "settings-prop",
      incoming: wallpaper,
      normalized,
    });
    updateSettings({ wallpaper: normalized });
  }, [normalizeWallpaper, updateSettings]);

  const handlePageError = useCallback((error: Error) => {
    setErrorMessage(error.message || "未知错误");
  }, []);

  useEffect(() => {
    if (!errorMessage) {
      previousErrorToastRef.current = null;
      return;
    }

    if (previousErrorToastRef.current === errorMessage) {
      return;
    }

    previousErrorToastRef.current = errorMessage;
    showToast(errorMessage, "error");
  }, [errorMessage]);

  return (
    <>
      <div className="flex h-screen bg-transparent">
        {/* 侧边栏 - 桌面端 */}
        <div className="hidden lg:block lg:flex shrink-0">
          <Sidebar currentPage={page} onNavigate={navigateTo} />
        </div>

        {/* 主内容区 */}
        <main className="flex-1 flex flex-col overflow-hidden pb-20 lg:pb-0">
          {/* 移动端顶部工具条：承载 stats / settings（次级导航，底部 nav 仅保留 5 个主入口） */}
          <nav className="my-topbar-utility lg:hidden" aria-label={t("common.app_name")}>
            <button
              type="button"
              data-testid="nav-stats"
              aria-current={page === "stats" ? "page" : undefined}
              className={`my-topbar-utility-item ${page === "stats" ? "active" : ""}`}
              onClick={() => navigateTo("stats")}
            >
              <ChartIcon className="h-5 w-5" />
              <span>{t("nav.stats")}</span>
            </button>
            <button
              type="button"
              data-testid="nav-settings"
              aria-current={page === "settings" ? "page" : undefined}
              className={`my-topbar-utility-item ${page === "settings" ? "active" : ""}`}
              onClick={() => navigateTo("settings")}
            >
              <SettingsIcon className="h-5 w-5" />
              <span>{t("nav.settings")}</span>
            </button>
          </nav>
          <ErrorBoundary onError={handlePageError}>
            <div className={page === "timer" ? "flex-1" : "hidden"}>
              <TimerPage
                active={page === "timer"}
                onHabitsClick={() => navigateTo("habits")}
              />
            </div>
            {page === "habits" && (
              <HabitsPage
                onStatsClick={() => navigateTo("stats")}
                onSettingsClick={() => navigateTo("settings")}
              />
            )}
            {page === "stats" && (
              <StatsPage onBackClick={() => navigateTo("timer")} />
            )}
            {page === "tasks" && <TasksPage />}
            {page === "plan" && <PlanPage />}
            {page === "settings" && (
              <SettingsPage
                onBackClick={() => navigateTo("timer")}
                wallpaper={globalWallpaper}
                onWallpaperChange={handleWallpaperChange}
              />
            )}
          </ErrorBoundary>
        </main>
      </div>

      <ToastContainer />

      <KeystoreUnlockModal
        status={credentialStatus}
        unlocking={credentialUnlocking}
        error={credentialUnlockError}
        onUnlock={unlockCredentials}
      />

      {/* 底部导航 - 移动端 */}
      <nav
        className="my-bottom-nav lg:hidden fixed inset-x-0 bottom-0 w-full z-50"
        data-testid="bottom-nav"
        aria-label={t("nav.timer")}
      >
        <button
          type="button"
          data-testid="nav-timer"
          aria-current={page === "timer" ? "page" : undefined}
          className={`my-bottom-nav-item ${page === "timer" ? "active" : ""}`}
          onClick={() => navigateTo("timer")}
        >
          <TimerIconComponent className="h-5 w-5" />
          <span className="btm-nav-label">{t("nav.timer")}</span>
        </button>
        <button
          type="button"
          data-testid="nav-habits"
          aria-current={page === "habits" ? "page" : undefined}
          className={`my-bottom-nav-item ${page === "habits" ? "active" : ""}`}
          onClick={() => navigateTo("habits")}
        >
          <HabitsIconComponent className="h-5 w-5" />
          <span className="btm-nav-label">{t("nav.habits")}</span>
        </button>
        {capabilities.tasks && (
          <button
            type="button"
            data-testid="nav-tasks"
            aria-current={page === "tasks" ? "page" : undefined}
            className={`my-bottom-nav-item ${page === "tasks" ? "active" : ""}`}
            onClick={() => navigateTo("tasks")}
          >
            <CheckIconComponent className="h-5 w-5" />
            <span className="btm-nav-label">{t("tasks.nav_label_short")}</span>
          </button>
        )}
        {capabilities.schedule && (
          <button
            type="button"
            data-testid="nav-plan"
            aria-current={page === "plan" ? "page" : undefined}
            className={`my-bottom-nav-item ${page === "plan" ? "active" : ""}`}
            onClick={() => navigateTo("plan")}
          >
            <CalendarIcon className="h-5 w-5" />
            <span className="btm-nav-label">{t("plan.nav_label_short")}</span>
          </button>
        )}
      </nav>
    </>
  );
};
