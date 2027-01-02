import type { FunctionalComponent } from "preact";
import { useState, useEffect, useRef, useMemo } from "preact/hooks";
import { Header } from "./components/Header";
import { t } from "./utils/i18n";
import { getAPIClient } from "./utils/apiClientSingleton";
import { capabilities } from "./utils/platformApi";
import { getToday, getDaysAgo } from "./utils/formatters";
// 图表库收敛（Task 4）：统计页只依赖 chart.js 一套，静态 import 与动态 import
// 在 viteSingleFile 产物里体积一致，静态写法更简单也少一次异步竞态。
import { Chart, registerables } from "chart.js";
import type { ArcElement, ChartConfiguration, Plugin } from "chart.js";
import { isPerfDebugEnabled, isWebViewRuntime, logError, logPerf } from "./utils/logger";
import type { FocusStatsDTO, TaskStatsDTO } from "./types/tasks";

interface Habit {
  id: number;
  name: string;
  color: string;
}

interface Session {
  habit_id: number;
  duration_seconds: number;
  date: string;
}

interface PerformanceMemoryInfo {
  usedJSHeapSize: number;
  totalJSHeapSize: number;
}

type TimeRange = "today" | "week" | "month" | "custom";

const parseHabitId = (raw: unknown): number | null => {
  if (typeof raw === "number") {
    return Number.isFinite(raw) ? raw : null;
  }

  if (typeof raw === "string") {
    const trimmed = raw.trim();
    if (!trimmed) return null;

    const numeric = Number(trimmed);
    return Number.isFinite(numeric) ? numeric : null;
  }

  return null;
};

const getIsWebView = (): boolean => isWebViewRuntime();

const getPerformanceMemory = (): PerformanceMemoryInfo | null => {
  const memory = (performance as Performance & { memory?: PerformanceMemoryInfo }).memory;
  return memory ?? null;
};

const formatMinutesAsHoursAndMinutes = (totalMinutes: number): string => {
  const numericMinutes = Number(totalMinutes);
  const safeMinutes = Math.max(0, Number.isFinite(numericMinutes) ? Math.floor(numericMinutes) : 0);
  const hours = Math.floor(safeMinutes / 60);
  const minutes = safeMinutes % 60;
  return `${hours}${t("common.hours")} ${minutes}${t("common.minutes")}`;
};

const formatSecondsAsHoursAndMinutes = (totalSeconds: number): string => {
  const numericSeconds = Number(totalSeconds);
  const safeSeconds = Math.max(0, Number.isFinite(numericSeconds) ? Math.floor(numericSeconds) : 0);
  const totalMinutes = Math.floor(safeSeconds / 60);
  return formatMinutesAsHoursAndMinutes(totalMinutes);
};

// 图表文字统一走应用自身的字体栈，避免 canvas 默认字体与页面观感脱节。
const CHART_FONT_FAMILY =
  "-apple-system, BlinkMacSystemFont, 'Segoe UI', 'Helvetica Neue', Arial, sans-serif";

interface DonutCenterTextState {
  label: string;
  value: string;
  labelColor: string;
  valueColor: string;
}

/**
 * 环形图中心文本插件：默认显示「总计 / 总时长」，
 * 悬停某一段时改为显示该段的名字与时长（对齐原 ApexCharts 环形图语义）。
 */
const createDonutCenterTextPlugin = (state: DonutCenterTextState): Plugin<"doughnut"> => ({
  id: "statsDonutCenterText",
  afterDatasetsDraw(chart) {
    const arc = chart.getDatasetMeta(0)?.data?.[0] as ArcElement | undefined;
    const chartArea = chart.chartArea;
    if (!arc || !chartArea) return;

    // 环形图绘制在 chartArea 中央（legend 已从 chartArea 中扣除），
    // 不能用 ArcElement.getCenterPoint：它返回的是弧段自身的中点。
    const center = {
      x: (chartArea.left + chartArea.right) / 2,
      y: (chartArea.top + chartArea.bottom) / 2,
    };
    let label = state.label;
    let value = state.value;

    const activeElements = chart.tooltip?.getActiveElements?.() ?? [];
    if (activeElements.length > 0) {
      const index = activeElements[0]?.index;
      if (typeof index === "number") {
        const rawLabel = chart.data.labels?.[index];
        label = typeof rawLabel === "string" || typeof rawLabel === "number" ? String(rawLabel) : "";
        const raw = chart.data.datasets[0]?.data?.[index];
        value = formatSecondsAsHoursAndMinutes(Number(raw ?? 0));
      }
    }

    const ctx = chart.ctx;
    ctx.save();
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillStyle = state.labelColor;
    ctx.font = `500 12px ${CHART_FONT_FAMILY}`;
    ctx.fillText(label, center.x, center.y - 13);
    ctx.fillStyle = state.valueColor;
    ctx.font = `600 18px ${CHART_FONT_FAMILY}`;
    ctx.fillText(value, center.x, center.y + 9);
    ctx.restore();
  },
});

export const StatsPage: FunctionalComponent = () => {
  const [timeRange, setTimeRange] = useState<TimeRange>("week");
  const [uiTimeRange, setUiTimeRange] = useState<TimeRange>("week");
  const [habits, setHabits] = useState<Habit[]>([]);
  const [sessions, setSessions] = useState<Session[]>([]);
  const [taskStats, setTaskStats] = useState<TaskStatsDTO | null>(null);
  const [focusStats, setFocusStats] = useState<FocusStatsDTO | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [selectedHabitId, setSelectedHabitId] = useState<number | null>(null);
  const [uiSelectedHabitId, setUiSelectedHabitId] = useState<number | null>(null);
  
  const pieChartCanvasRef = useRef<HTMLCanvasElement>(null);
  const barChartCanvasRef = useRef<HTMLCanvasElement>(null);
  const pieChartInstanceRef = useRef<Chart<"doughnut"> | null>(null);
  const barChartInstanceRef = useRef<Chart<"bar"> | null>(null);
  const ChartJsRegisteredRef = useRef(false);
  const isWebViewRef = useRef(getIsWebView());
  const isMountedRef = useRef(true);
  const chartRenderVersionRef = useRef(0);
  const pieCenterTextRef = useRef<DonutCenterTextState | null>(null);
  const pieUpdateQueueRef = useRef<Promise<void>>(Promise.resolve());
  const barUpdateQueueRef = useRef<Promise<void>>(Promise.resolve());
  const statsScrollRef = useRef<HTMLDivElement>(null);
  const isScrollingRef = useRef(false);
  const scrollResumeTimerRef = useRef<number | null>(null);
  const timeRangeRafRef = useRef<number | null>(null);
  const habitFilterRafRef = useRef<number | null>(null);

  const setChartInteractionPaused = (paused: boolean) => {
    if (isScrollingRef.current === paused) return;
    isScrollingRef.current = paused;

    try {
      const pieChart = pieChartInstanceRef.current;
      if (pieChart) {
        if (pieChart.options.plugins?.tooltip) {
          pieChart.options.plugins.tooltip.enabled = !paused;
        }
        pieChart.options.events = paused
          ? ["click", "touchstart", "touchmove"]
          : ["mousemove", "mouseout", "click", "touchstart", "touchmove"];
        pieChart.update("none");
      }
    } catch {
    }

    try {
      const barChart = barChartInstanceRef.current;
      if (barChart) {
        if (barChart.options.plugins?.tooltip) {
          barChart.options.plugins.tooltip.enabled = !paused;
        }
        barChart.options.events = paused
          ? ["click", "touchstart", "touchmove"]
          : ["mousemove", "mouseout", "click", "touchstart", "touchmove"];
        barChart.update("none");
      }
    } catch {
    }
  };

  const enqueueChartTask = (
    queueRef: { current: Promise<void> },
    task: () => void | Promise<void>,
  ): Promise<void> => {
    queueRef.current = queueRef.current
      .catch(() => {
      })
      .then(task);
    return queueRef.current;
  };

  const ensureChartJsRegistered = () => {
    if (!ChartJsRegisteredRef.current) {
      Chart.register(...registerables);
      ChartJsRegisteredRef.current = true;
    }
  };

  const applyTimeRange = (range: TimeRange) => {
    setUiTimeRange((prev) => (prev === range ? prev : range));
    if (timeRangeRafRef.current !== null) {
      cancelAnimationFrame(timeRangeRafRef.current);
    }

    timeRangeRafRef.current = requestAnimationFrame(() => {
      setTimeRange((prev) => (prev === range ? prev : range));
      timeRangeRafRef.current = null;
    });
  };

  const applyHabitFilter = (habitId: number | null) => {
    setUiSelectedHabitId((prev) => (prev === habitId ? prev : habitId));
    if (habitFilterRafRef.current !== null) {
      cancelAnimationFrame(habitFilterRafRef.current);
    }

    habitFilterRafRef.current = requestAnimationFrame(() => {
      setSelectedHabitId((prev) => (prev === habitId ? prev : habitId));
      habitFilterRafRef.current = null;
    });
  };

  const loadData = async () => {
    const startAt = performance.now();
    setIsLoading(true);
    try {
      const client = getAPIClient();
      let startDate = "";
      let endDate = "";
      const today = getToday();
      
      if (timeRange === "today") {
        startDate = endDate = today;
      } else if (timeRange === "week") {
        startDate = getDaysAgo(7);
        endDate = today;
      } else if (timeRange === "month") {
        startDate = getDaysAgo(30);
        endDate = today;
      }

      const habitsStartAt = performance.now();
      const habitsData = await client.getHabits();
      const habitsDurationMs = Math.round(performance.now() - habitsStartAt);

      const sessionsStartAt = performance.now();
      const sessionsData = startDate && endDate
        ? await client.getSessions(undefined, startDate, endDate)
        : [];
      const sessionsDurationMs = Math.round(performance.now() - sessionsStartAt);

      setHabits(Array.isArray(habitsData) ? habitsData : []);
      setSessions(Array.isArray(sessionsData) ? sessionsData : []);

      // 待办统计与专注分组统计：独立容错，接口缺失/失败不影响习惯统计渲染。
      const range = startDate && endDate ? { from: startDate, to: endDate } : undefined;
      let taskStatsData: TaskStatsDTO | null = null;
      if (capabilities.tasks && typeof client.getTaskStats === "function") {
        try {
          taskStatsData = await client.getTaskStats(range);
        } catch (taskStatsError) {
          console.error("[Stats] getTaskStats error:", taskStatsError);
        }
      }
      setTaskStats(taskStatsData);

      let focusStatsData: FocusStatsDTO | null = null;
      if (capabilities.tasks && typeof client.getFocusStats === "function") {
        try {
          focusStatsData = await client.getFocusStats({
            ...(range ?? {}),
            group_by: "task",
          });
        } catch (focusStatsError) {
          console.error("[Stats] getFocusStats error:", focusStatsError);
        }
      }
      setFocusStats(focusStatsData);

      const memoryInfo: Record<string, number> = {};
      const perfMemory = getPerformanceMemory();
      if (perfMemory) {
        memoryInfo.usedJSHeapSizeMB = Math.round(perfMemory.usedJSHeapSize / 1048576);
        memoryInfo.totalJSHeapSizeMB = Math.round(perfMemory.totalJSHeapSize / 1048576);
      }

      logPerf("Stats.loadData.success", {
        timeRange,
        habitsCount: Array.isArray(habitsData) ? habitsData.length : 0,
        sessionsCount: Array.isArray(sessionsData) ? sessionsData.length : 0,
        apiGetHabitsMs: habitsDurationMs,
        apiGetSessionsMs: sessionsDurationMs,
        totalDurationMs: Math.round(performance.now() - startAt),
        ...memoryInfo,
      });
    } catch (e) {
      console.error("[Stats] loadData error:", e);
      logPerf("Stats.loadData.error", {
        timeRange,
        durationMs: Math.round(performance.now() - startAt),
      });
    } finally {
      setIsLoading(false);
    }
  };

  useEffect(() => {
    void loadData();
  }, [timeRange]);

  useEffect(() => {
    return () => {
      isMountedRef.current = false;
      chartRenderVersionRef.current += 1;
      if (timeRangeRafRef.current !== null) {
        cancelAnimationFrame(timeRangeRafRef.current);
      }
      if (habitFilterRafRef.current !== null) {
        cancelAnimationFrame(habitFilterRafRef.current);
      }
      pieChartInstanceRef.current?.destroy();
      barChartInstanceRef.current?.destroy();
      pieChartInstanceRef.current = null;
      barChartInstanceRef.current = null;
      pieCenterTextRef.current = null;
    };
  }, []);

  const normalizedSelectedHabitId = useMemo(() => {
    if (selectedHabitId === null) return null;
    return parseHabitId(selectedHabitId);
  }, [selectedHabitId]);

  const filteredSessions = useMemo(() => {
    if (normalizedSelectedHabitId === null) return sessions;
    return sessions.filter((s) => parseHabitId(s.habit_id) === normalizedSelectedHabitId);
  }, [sessions, normalizedSelectedHabitId]);

  const pieData = useMemo(() => {
    const canShow = normalizedSelectedHabitId === null && sessions.length > 0 && habits.length > 0;
    if (!canShow) {
      return { canShow: false, series: [] as number[], labels: [] as string[], colors: [] as string[] };
    }

    const totalsByHabit = new Map<number, number>();
    for (const session of sessions) {
      const habitId = parseHabitId(session.habit_id);
      if (habitId === null) continue;
      totalsByHabit.set(habitId, (totalsByHabit.get(habitId) || 0) + (session.duration_seconds || 0));
    }

    const validHabits = habits.filter((habit) => parseHabitId(habit.id) !== null);
    const series = validHabits.map((habit) => totalsByHabit.get(parseHabitId(habit.id) as number) || 0);
    const hasPositiveData = series.some((value) => value > 0);

    if (!hasPositiveData) {
      return { canShow: false, series: [] as number[], labels: [] as string[], colors: [] as string[] };
    }

    return {
      canShow: true,
      series,
      labels: validHabits.map((habit) => habit.name),
      colors: validHabits.map((habit) => habit.color || "#6366f1"),
    };
  }, [sessions, habits, normalizedSelectedHabitId]);

  const barData = useMemo(() => {
    const dailyMap = new Map<string, number>();
    for (const session of filteredSessions) {
      dailyMap.set(session.date, (dailyMap.get(session.date) || 0) + (session.duration_seconds || 0));
    }

    const sortedDates = Array.from(dailyMap.keys()).sort();
    const seriesData = sortedDates.map((date) => Math.round((dailyMap.get(date) || 0) / 60));

    return {
      categories: sortedDates,
      seriesData,
    };
  }, [filteredSessions]);

  useEffect(() => {
    if (isLoading) return;

    const renderVersion = chartRenderVersionRef.current + 1;
    chartRenderVersionRef.current = renderVersion;
    const isRenderActive = () => {
      return isMountedRef.current && chartRenderVersionRef.current === renderVersion;
    };

    const updateStartAt = performance.now();
    const isLightMode = typeof document !== "undefined" && document.documentElement.classList.contains("light-mode");
    const readCssVar = (name: string) => {
      if (typeof document === "undefined") return "";
      return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    };
    // 读主题 token；取不到时（jsdom / 样式未注入）按深浅主题给最低限度的兜底，
    // 保证文字与底色不会同色。
    const chartTextColor = readCssVar("--my-on-surface") || (isLightMode ? "#2a1f14" : "#f3f4f6");
    const chartMutedTextColor = readCssVar("--my-on-surface-variant") || (isLightMode ? "#484131" : "#9ca3af");
    const chartGridColor = readCssVar("--my-outline") || "#374151";
    const chartAccentColor = readCssVar("--accent-color") || "#6366f1";
    // tooltip 底色跟随卡片面 token（对齐 globals.css 里 apex tooltip 的既有着色）。
    const chartTooltipBgColor = readCssVar("--my-surface-strong") || (isLightMode ? "#e7dac3" : "#202026");

    const renderPieChart = () => {
      const pieStartAt = performance.now();
      if (!isRenderActive()) return;

      if (!pieChartCanvasRef.current || !pieChartCanvasRef.current.isConnected) {
        // 饼图容器可能因快速切换被卸载，先销毁旧实例避免后续操作悬挂 DOM。
        pieChartInstanceRef.current?.destroy();
        pieChartInstanceRef.current = null;
        pieCenterTextRef.current = null;
        return;
      }

      if (!pieData.canShow) {
        // 无数据或筛选态下直接销毁，避免后续快速切换时在旧容器上 update。
        pieChartInstanceRef.current?.destroy();
        pieChartInstanceRef.current = null;
        pieCenterTextRef.current = null;
        return;
      }

      if (
        pieChartInstanceRef.current
        && pieChartInstanceRef.current.canvas !== pieChartCanvasRef.current
      ) {
        // 新旧 canvas 已替换（条件渲染），销毁旧实例强制在新容器重建。
        pieChartInstanceRef.current.destroy();
        pieChartInstanceRef.current = null;
        pieCenterTextRef.current = null;
      }

      const totalSeconds = pieData.series.reduce((sum, value) => sum + value, 0);
      const pieEvents: (keyof HTMLElementEventMap)[] | undefined = isWebViewRef.current
        ? (isScrollingRef.current
          ? ["click", "touchstart", "touchmove"]
          : ["mousemove", "mouseout", "click", "touchstart", "touchmove"])
        : undefined;

      if (!pieChartInstanceRef.current) {
        ensureChartJsRegistered();
        if (!isRenderActive() || !pieChartCanvasRef.current) return;

        const centerText: DonutCenterTextState = {
          label: "总计",
          value: formatSecondsAsHoursAndMinutes(totalSeconds),
          labelColor: chartMutedTextColor,
          valueColor: chartTextColor,
        };
        pieCenterTextRef.current = centerText;

        const pieConfig: ChartConfiguration<"doughnut"> = {
          type: "doughnut",
          data: {
            labels: pieData.labels,
            datasets: [
              {
                data: pieData.series,
                backgroundColor: pieData.colors,
                borderWidth: 0,
              },
            ],
          },
          plugins: [createDonutCenterTextPlugin(centerText)],
          options: {
            responsive: true,
            maintainAspectRatio: false,
            cutout: "65%",
            animation: {
              duration: isWebViewRef.current ? 180 : 300,
              easing: "easeOutQuart" as const,
            },
            events: pieEvents,
            plugins: {
              legend: {
                position: "bottom",
                labels: {
                  color: chartTextColor,
                  usePointStyle: true,
                  pointStyle: "circle",
                  boxWidth: 8,
                  boxHeight: 8,
                  padding: 12,
                },
              },
              tooltip: {
                enabled: !isScrollingRef.current,
                backgroundColor: chartTooltipBgColor,
                titleColor: chartTextColor,
                bodyColor: chartTextColor,
                borderColor: chartGridColor,
                borderWidth: 1,
                callbacks: {
                  label: (context) => {
                    const value = Number(context.raw ?? 0);
                    return formatSecondsAsHoursAndMinutes(value);
                  },
                },
              },
            },
          },
        };

        pieChartInstanceRef.current = new Chart(pieChartCanvasRef.current, pieConfig);
        if (!isRenderActive()) return;
        logPerf("Stats.chart.pie.initialRender", {
          points: pieData.series.length,
          durationMs: Math.round(performance.now() - pieStartAt),
        });
        return;
      }

      if (!isRenderActive() || !pieChartCanvasRef.current.isConnected) {
        pieChartInstanceRef.current?.destroy();
        pieChartInstanceRef.current = null;
        pieCenterTextRef.current = null;
        return;
      }

      try {
        const pieChart = pieChartInstanceRef.current;
        pieChart.data.labels = pieData.labels;
        pieChart.data.datasets[0].data = pieData.series;
        pieChart.data.datasets[0].backgroundColor = pieData.colors;

        const legend = pieChart.options.plugins?.legend;
        if (legend?.labels) {
          legend.labels.color = chartTextColor;
        }
        const tooltip = pieChart.options.plugins?.tooltip;
        if (tooltip) {
          tooltip.enabled = !isScrollingRef.current;
          tooltip.backgroundColor = chartTooltipBgColor;
          tooltip.titleColor = chartTextColor;
          tooltip.bodyColor = chartTextColor;
          tooltip.borderColor = chartGridColor;
        }
        if (pieCenterTextRef.current) {
          pieCenterTextRef.current.value = formatSecondsAsHoursAndMinutes(totalSeconds);
          pieCenterTextRef.current.labelColor = chartMutedTextColor;
          pieCenterTextRef.current.valueColor = chartTextColor;
        }

        pieChart.update();
      } catch (error) {
        // 图表更新失败时重建实例，避免后续状态持续损坏。
        pieChartInstanceRef.current?.destroy();
        pieChartInstanceRef.current = null;
        pieCenterTextRef.current = null;
        if (!isRenderActive()) return;
        throw error;
      }
      logPerf("Stats.chart.pie.update", {
        points: pieData.series.length,
        durationMs: Math.round(performance.now() - pieStartAt),
      });
    };

    const renderBarChart = () => {
      const barStartAt = performance.now();
      if (!isRenderActive()) return;

      if (!barChartCanvasRef.current || !barChartCanvasRef.current.isConnected) {
        // 柱图容器在空数据或快速切换下会被卸载，旧实例必须清理。
        barChartInstanceRef.current?.destroy();
        barChartInstanceRef.current = null;
        return;
      }

      const barAnimationDuration = isWebViewRef.current ? 180 : 300;
      const barAnimationEasing = "easeOutQuart" as const;
      const barEvents: (keyof HTMLElementEventMap)[] | undefined = isWebViewRef.current
        ? (isScrollingRef.current
          ? ["click", "touchstart", "touchmove"]
          : ["mousemove", "mouseout", "click", "touchstart", "touchmove"])
        : undefined;

      if (barData.seriesData.length === 0) {
        // 对应 UI 会移除 canvas，销毁实例避免指向旧 canvas 导致不出图。
        barChartInstanceRef.current?.destroy();
        barChartInstanceRef.current = null;
        return;
      }

      if (
        barChartInstanceRef.current
        && barChartInstanceRef.current.canvas !== barChartCanvasRef.current
      ) {
        // 新旧 canvas 已替换（条件渲染），销毁旧实例强制在新容器重建。
        barChartInstanceRef.current.destroy();
        barChartInstanceRef.current = null;
      }

      if (!barChartInstanceRef.current) {
        ensureChartJsRegistered();
        if (!isRenderActive() || !barChartCanvasRef.current) return;

        const config: ChartConfiguration<"bar"> = {
          type: "bar",
          data: {
            labels: barData.categories,
            datasets: [
              {
                label: t("stats.total_focus_time"),
                data: barData.seriesData,
                backgroundColor: chartAccentColor,
                borderRadius: 4,
                maxBarThickness: 42,
              },
            ],
          },
          options: {
            responsive: true,
            maintainAspectRatio: false,
            animation: {
              duration: barAnimationDuration,
              easing: barAnimationEasing,
            },
            plugins: {
              legend: {
                display: false,
                labels: { color: chartMutedTextColor },
              },
              tooltip: {
                enabled: !isScrollingRef.current,
                callbacks: {
                  label: (context) => {
                    const value = Number(context.raw || 0);
                    return `${context.dataset.label || ""}: ${formatMinutesAsHoursAndMinutes(value)}`;
                  },
                },
              },
            },
            events: barEvents,
            scales: {
              x: {
                grid: { color: chartGridColor },
                ticks: { color: chartMutedTextColor },
              },
              y: {
                grid: { color: chartGridColor },
                ticks: {
                  color: chartMutedTextColor,
                  callback: (value) => formatMinutesAsHoursAndMinutes(Number(value || 0)),
                },
              },
            },
          },
        };

        barChartInstanceRef.current = new Chart(barChartCanvasRef.current, config);
        if (!isRenderActive()) return;
        logPerf("Stats.chart.bar.initialRender", {
          points: barData.seriesData.length,
          durationMs: Math.round(performance.now() - barStartAt),
        });
        return;
      }

      if (!isRenderActive() || !barChartCanvasRef.current.isConnected) {
        barChartInstanceRef.current?.destroy();
        barChartInstanceRef.current = null;
        return;
      }

      try {
        const barChart = barChartInstanceRef.current;
        barChart.data.labels = barData.categories;
        barChart.data.datasets[0].label = t("stats.total_focus_time");
        barChart.data.datasets[0].data = barData.seriesData;

        const xScale = barChart.options.scales?.x;
        const yScale = barChart.options.scales?.y;
        if (xScale) {
          xScale.grid = { color: chartGridColor };
          xScale.ticks = { color: chartMutedTextColor };
        }
        if (yScale) {
          yScale.grid = { color: chartGridColor };
          yScale.ticks = {
            color: chartMutedTextColor,
            callback: (value) => formatMinutesAsHoursAndMinutes(Number(value || 0)),
          };
        }

        barChart.update();
      } catch (error) {
        // 图表更新失败时重建实例，避免后续状态持续损坏。
        barChartInstanceRef.current?.destroy();
        barChartInstanceRef.current = null;
        if (!isRenderActive()) return;
        throw error;
      }
      logPerf("Stats.chart.bar.update", {
        points: barData.seriesData.length,
        durationMs: Math.round(performance.now() - barStartAt),
      });
    };

    void enqueueChartTask(pieUpdateQueueRef, () => {
      if (!isRenderActive()) return;
      renderPieChart();
    }).catch((error) => {
      if (!isRenderActive()) return;
      logError("统计页饼图更新失败", error instanceof Error ? error : undefined);
    });
    void enqueueChartTask(barUpdateQueueRef, () => {
      if (!isRenderActive()) return;
      renderBarChart();
    }).catch((error) => {
      if (!isRenderActive()) return;
      logError("统计页柱图更新失败", error instanceof Error ? error : undefined);
    });

    requestAnimationFrame(() => {
      if (!isRenderActive()) return;
      const memoryInfo: Record<string, number> = {};
      const perfMemory = getPerformanceMemory();
      if (perfMemory) {
        memoryInfo.usedJSHeapSizeMB = Math.round(perfMemory.usedJSHeapSize / 1048576);
        memoryInfo.totalJSHeapSizeMB = Math.round(perfMemory.totalJSHeapSize / 1048576);
      }
      logPerf("Stats.effect.frame", {
        sessions: sessions.length,
        filteredSessions: filteredSessions.length,
        totalEffectMs: Math.round(performance.now() - updateStartAt),
        ...memoryInfo,
      });
    });
  }, [isLoading, pieData, barData]);

  useEffect(() => {
    if (!isPerfDebugEnabled()) return;
    logPerf("Stats.filter.changed", {
      timeRange,
      selectedHabitId,
      sessions: sessions.length,
      filtered: filteredSessions.length,
      piePoints: pieData.series.length,
      barPoints: barData.seriesData.length,
    });
  }, [timeRange, selectedHabitId, sessions.length, filteredSessions.length, pieData.series.length, barData.seriesData.length]);

  useEffect(() => {
    if (!isPerfDebugEnabled()) return;
    const scrollEl = statsScrollRef.current;
    if (!scrollEl) return;

    let rafId: number | null = null;
    let wheelStartAt = 0;

    const onWheel = () => {
      if (scrollResumeTimerRef.current !== null) {
        clearTimeout(scrollResumeTimerRef.current);
        scrollResumeTimerRef.current = null;
      }

      setChartInteractionPaused(true);
      wheelStartAt = performance.now();
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
      }
      rafId = requestAnimationFrame(() => {
        const durationMs = Math.round(performance.now() - wheelStartAt);
        if (durationMs >= 24) {
          logPerf("Stats.scroll.frame", {
            durationMs,
            scrollTop: Math.round(scrollEl.scrollTop),
          });
        }
        rafId = null;
      });

      scrollResumeTimerRef.current = window.setTimeout(() => {
        setChartInteractionPaused(false);
        scrollResumeTimerRef.current = null;
      }, 180);
    };

    scrollEl.addEventListener("wheel", onWheel, { passive: true });
    return () => {
      scrollEl.removeEventListener("wheel", onWheel);
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
      }
      if (scrollResumeTimerRef.current !== null) {
        clearTimeout(scrollResumeTimerRef.current);
        scrollResumeTimerRef.current = null;
      }
      setChartInteractionPaused(false);
    };
  }, []);

  const totalSeconds = useMemo(() => {
    return filteredSessions.reduce((sum, session) => sum + (session.duration_seconds || 0), 0);
  }, [filteredSessions]);

  const totalSessions = filteredSessions.length;

  return (
    <div className="flex flex-col flex-1 bg-transparent pb-16 lg:pb-0 min-h-0">
      <Header
        title={t("stats.title") || "统计"}
        showSettings={false}
      />

      <div ref={statsScrollRef} className="flex-1 overflow-y-auto px-4 pb-4 space-y-6 min-h-0">
        <div className="my-surface-panel flex flex-col gap-4 p-4">
          <div className="flex flex-wrap gap-2">
            {(["today", "week", "month"] as TimeRange[]).map((range) => (
              <button
                key={range}
                className={`my-filter-btn ${uiTimeRange === range ? "my-filter-btn-active" : ""}`}
                style={{ touchAction: "manipulation" }}
                onPointerDown={() => applyTimeRange(range)}
                onClick={() => applyTimeRange(range)}
              >
                {range === "today" ? t("stats.today") : range === "week" ? t("stats.this_week") : t("stats.this_month")}
              </button>
            ))}
          </div>

          <div className="h-px bg-[color:color-mix(in_oklab,var(--my-outline)_18%,transparent)]" />

          <div className="flex gap-2 overflow-x-auto pb-1">
            <button
              className={`my-filter-btn ${uiSelectedHabitId === null ? "my-filter-btn-active" : ""}`}
              style={{ touchAction: "manipulation" }}
              onPointerDown={() => applyHabitFilter(null)}
              onClick={() => applyHabitFilter(null)}
            >
              {t("stats.all")}
            </button>
            {habits.map((h) => (
              <button
                key={h.id}
                className={`my-filter-btn ${uiSelectedHabitId === h.id ? "my-filter-btn-active" : ""}`}
                style={{ touchAction: "manipulation" }}
                onPointerDown={() => applyHabitFilter(h.id)}
                onClick={() => applyHabitFilter(h.id)}
              >
                <span className="w-2 h-2 rounded-full mr-1" style={{ backgroundColor: h.color }} />
                {h.name}
              </button>
            ))}
          </div>
        </div>

        <div className="grid grid-cols-2 gap-4">
          <div className="card my-surface-card">
            <div className="card-body p-4">
              <h3 className="text-sm text-base-content/60">{t("stats.total_focus_time")}</h3>
              <p className="text-2xl font-bold text-primary">{formatSecondsAsHoursAndMinutes(totalSeconds)}</p>
            </div>
          </div>
          <div className="card my-surface-card">
            <div className="card-body p-4">
              <h3 className="text-sm text-base-content/60">{t("stats.completion_count")}</h3>
              <p className="text-2xl font-bold text-secondary">{totalSessions}</p>
            </div>
          </div>
        </div>

        {capabilities.tasks && (
        <div className="card my-surface-card" data-testid="todo-stats-card">
          <div className="card-body p-4">
            <h3 className="text-lg font-semibold mb-4">{t("stats.todo_section")}</h3>
            {isLoading ? (
              <div className="flex items-center justify-center py-6">
                <span className="loading loading-spinner loading-lg"></span>
              </div>
            ) : !taskStats ? (
              <div className="py-6 text-center text-base-content/50">{t("stats.no_data")}</div>
            ) : (
              <div className="space-y-4">
                <div className="grid grid-cols-3 gap-3">
                  <div className="my-surface-card rounded-xl px-3 py-2">
                    <h4 className="m-0 text-xs text-base-content/60">{t("stats.task_created")}</h4>
                    <p
                      className="m-0 text-2xl font-bold text-primary"
                      data-testid="todo-stat-created"
                    >
                      {taskStats.created}
                    </p>
                  </div>
                  <div className="my-surface-card rounded-xl px-3 py-2">
                    <h4 className="m-0 text-xs text-base-content/60">{t("stats.task_completed")}</h4>
                    <p
                      className="m-0 text-2xl font-bold text-secondary"
                      data-testid="todo-stat-completed"
                    >
                      {taskStats.completed}
                    </p>
                  </div>
                  <div className="my-surface-card rounded-xl px-3 py-2">
                    <h4 className="m-0 text-xs text-base-content/60">{t("stats.task_overdue_open")}</h4>
                    <p
                      className="m-0 text-2xl font-bold text-error"
                      data-testid="todo-stat-overdue"
                    >
                      {taskStats.overdue_open}
                    </p>
                  </div>
                </div>
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <div data-testid="todo-stats-projects">
                    <h4 className="m-0 mb-2 text-sm font-medium">{t("stats.by_project")}</h4>
                    {taskStats.by_project.length === 0 ? (
                      <p className="m-0 text-sm text-base-content/50">{t("stats.no_data")}</p>
                    ) : (
                      <ul className="m-0 list-none space-y-1 p-0 text-sm">
                        {taskStats.by_project.map((item) => (
                          <li key={item.project_id} className="flex items-center justify-between gap-2">
                            <span>{item.name}</span>
                            <span className="text-base-content/60">
                              {t("stats.completed_open", {
                                completed: item.completed,
                                open: item.open,
                              })}
                            </span>
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                  <div data-testid="todo-stats-tags">
                    <h4 className="m-0 mb-2 text-sm font-medium">{t("stats.by_tag")}</h4>
                    {taskStats.by_tag.length === 0 ? (
                      <p className="m-0 text-sm text-base-content/50">{t("stats.no_data")}</p>
                    ) : (
                      <ul className="m-0 list-none space-y-1 p-0 text-sm">
                        {taskStats.by_tag.map((item) => (
                          <li key={item.tag_id} className="flex items-center justify-between gap-2">
                            <span>{item.name}</span>
                            <span className="text-base-content/60">
                              {t("stats.completed_open", {
                                completed: item.completed,
                                open: item.open,
                              })}
                            </span>
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                </div>
              </div>
            )}
          </div>
        </div>

        )}

        {capabilities.tasks && (
        <div className="card my-surface-card">
          <div className="card-body p-4">
            <h3 className="text-lg font-semibold mb-4">{t("stats.focus_by_task")}</h3>
            {isLoading ? (
              <div className="flex items-center justify-center py-6">
                <span className="loading loading-spinner loading-lg"></span>
              </div>
            ) : !focusStats || focusStats.entries.length === 0 ? (
              <div className="py-6 text-center text-base-content/50">{t("stats.no_data")}</div>
            ) : (
              <ul
                className="m-0 list-none space-y-2 p-0 text-sm"
                data-testid="todo-stats-focus"
              >
                {focusStats.entries.map((entry) => (
                  <li key={entry.key} className="flex items-center justify-between gap-2">
                    <span>{entry.label}</span>
                    <span className="text-base-content/60">
                      {formatSecondsAsHoursAndMinutes(entry.seconds)}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>

        )}

        {!selectedHabitId && (
          <div className="card my-surface-card">
            <div className="card-body p-4">
              <h3 className="text-lg font-semibold mb-4">{t("stats.time_distribution")}</h3>
              {isLoading ? (
                <div className="h-[300px] flex items-center justify-center">
                  <span className="loading loading-spinner loading-lg"></span>
                </div>
              ) : !pieData.canShow ? (
                <div className="h-[300px] flex items-center justify-center text-base-content/50">
                  {t("stats.no_data")}
                </div>
              ) : (
                <div className="relative h-[300px] w-full">
                  <canvas ref={pieChartCanvasRef} className="h-full w-full"></canvas>
                </div>
              )}
            </div>
          </div>
        )}

        <div className="card my-surface-card">
          <div className="card-body p-4">
            <h3 className="text-lg font-semibold mb-4">{t("stats.daily_trend")}</h3>
            {isLoading ? (
              <div className="h-[300px] flex items-center justify-center">
                <span className="loading loading-spinner loading-lg"></span>
              </div>
            ) : barData.seriesData.length === 0 ? (
              <div className="h-[300px] flex items-center justify-center text-base-content/50">
                {t("stats.no_data")}
              </div>
            ) : (
              <div className="relative h-[300px] w-full">
                <canvas ref={barChartCanvasRef} className="h-full w-full"></canvas>
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
};