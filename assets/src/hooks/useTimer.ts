/**
 * 计时器状态管理 Hook
 * 统一管理计时器状态和操作
 *
 * 计时状态以「累计已用秒数」为单一事实来源：
 * - 运行中由 startTimeRef（虚拟起点）推导累计秒数；
 * - 暂停时把累计秒数冻结进 elapsedRef；
 * - 窗口/页面重建时从服务端 `GET /api/state` 水合累计秒数与配置；
 * - 倒计时显示字段一律由 `deriveCountdown` 从累计秒数派生。
 */

import { useState, useEffect, useRef, useCallback } from "preact/hooks";
import { getAPIClient } from "../utils/apiClientSingleton";
import { logSuccess, logError } from "../utils/logger";
import { formatDuration } from "../utils/formatters";
import { deriveCountdown, nextBoundaryElapsed } from "../utils/timerMath";
import type { TimerState as ServerTimerState } from "../types/api";

export type TimerMode = "stopwatch" | "countdown";

/**
 * 计时器配置。
 */
export interface TimerConfig {
  /** 计时模式：正计时或倒计时。 */
  mode: TimerMode;
  /** 工作阶段的时长，单位为秒。 */
  workDuration: number;
  /** 休息阶段的时长，单位为秒。 */
  restDuration: number;
  /** 循环次数，0 表示不限制次数。 */
  loopCount: number;
}

/**
 * 计时器的运行时状态。
 */
export interface TimerState {
  /** 是否正在计时。 */
  isRunning: boolean;
  /** 是否已暂停计时。 */
  isPaused: boolean;
  /** 倒计时是否已完成。 */
  isFinished: boolean;
  /** 当前是否处于休息阶段。 */
  isResting: boolean;
  /** 当前循环轮次。 */
  currentRound: number;
  /** 已计时秒数。 */
  elapsedSeconds: number;
  /** 剩余秒数。 */
  remainingSeconds: number;
}

/**
 * useTimer 返回的计时器状态与控制方法。
 */
export interface UseTimerReturn {
  /** 当前计时器配置。 */
  timerConfig: TimerConfig;
  /** 是否正在计时。 */
  isRunning: boolean;
  /** 是否已暂停计时。 */
  isPaused: boolean;
  /** 倒计时是否已完成。 */
  isFinished: boolean;
  /** 当前是否处于休息阶段。 */
  isResting: boolean;
  /** 当前循环轮次。 */
  currentRound: number;
  /** 已计时秒数。 */
  elapsedSeconds: number;
  /** 剩余秒数。 */
  remainingSeconds: number;
  /** 按当前计时模式格式化后的显示时间。 */
  displayTime: string;

  /** 更新计时器配置，未提供的字段保持不变。 */
  setTimerConfig: (config: Partial<TimerConfig>) => void;
  /** 开始计时，可选关联一个习惯 ID。 */
  start: (habitId?: number) => Promise<void>;
  /** 暂停当前计时。 */
  pause: () => Promise<void>;
  /** 恢复计时，可选关联一个习惯 ID。 */
  resume: (habitId?: number) => Promise<void>;
  /** 重置计时器状态。 */
  reset: () => Promise<void>;
  /** 跳转到倒计时的下一个工作或休息阶段。 */
  skipToNext: () => void;
  /** 完成当前计时并返回本次已计时的秒数。 */
  finish: () => Promise<{ elapsed_seconds: number }>;
}

/**
 * useTimer 的可选参数。
 */
export interface UseTimerOptions {
  /**
   * 计时页是否处于激活状态。false 时停止每秒更新，恢复时立即按
   * wall clock 追赶一次。默认 true。
   */
  active?: boolean;
}

/**
 * 把累计已用秒数写进计时状态，并按当前模式派生显示字段。
 *
 * 倒计时字段（remainingSeconds / currentRound / isResting）只由
 * `deriveCountdown` 派生；正计时只需要 elapsedSeconds。
 *
 * @param prev 旧状态。
 * @param elapsed 累计已用秒数。
 * @param config 当前计时配置。
 * @returns 新状态。
 */
const applyElapsed = (prev: TimerState, elapsed: number, config: TimerConfig): TimerState => {
  if (config.mode === "stopwatch") {
    return { ...prev, elapsedSeconds: elapsed };
  }
  const derived = deriveCountdown(elapsed, config.workDuration, config.restDuration, config.loopCount);
  const isFinished = prev.isFinished || derived.isFinished;
  return {
    ...prev,
    elapsedSeconds: elapsed,
    remainingSeconds: derived.remainingSeconds,
    currentRound: derived.currentRound,
    isResting: derived.isResting,
    isFinished,
    ...(isFinished ? { isRunning: false } : {}),
  };
};

/**
 * 从服务端快照读取配置，缺字段时保留回退值。
 *
 * @param s 服务端 `/api/state` 返回。
 * @param fallback 本地当前配置。
 * @returns 合并后的配置。
 */
const readHydratedConfig = (s: ServerTimerState, fallback: TimerConfig): TimerConfig => ({
  mode: s.mode === "countdown" || s.mode === "stopwatch" ? s.mode : fallback.mode,
  workDuration: typeof s.work_duration === "number" ? s.work_duration : fallback.workDuration,
  restDuration: typeof s.rest_duration === "number" ? s.rest_duration : fallback.restDuration,
  loopCount: typeof s.loop_count === "number" ? s.loop_count : fallback.loopCount,
});

/**
 * 管理计时器配置、运行状态和计时控制操作。
 *
 * @param options 可选参数，见 {@link UseTimerOptions}。
 * @returns 计时器状态、格式化显示时间及控制方法。
 */
export const useTimer = (options: UseTimerOptions = {}): UseTimerReturn => {
  const { active = true } = options;
  const apiClientRef = useRef(getAPIClient());
  const intervalRef = useRef<number | null>(null);
  /** 虚拟起点（墙钟毫秒）：running 时 elapsed = floor((now - startTime)/1000)。 */
  const startTimeRef = useRef<number>(0);
  /** 累计已用秒数（暂停时冻结；恢复时据此重算虚拟起点）。 */
  const elapsedRef = useRef<number>(0);
  const sessionRecordedRef = useRef(false);
  const wasTickingRef = useRef(false);

  const [isVisible, setIsVisible] = useState(() =>
    typeof document === "undefined" ? true : document.visibilityState !== "hidden",
  );

  const [timerConfig, setTimerConfigState] = useState<TimerConfig>({
    mode: "stopwatch",
    workDuration: 25 * 60,
    restDuration: 5 * 60,
    loopCount: 0,
  });
  const timerConfigRef = useRef(timerConfig);
  timerConfigRef.current = timerConfig;

  const [timerState, setTimerState] = useState<TimerState>({
    isRunning: false,
    isPaused: false,
    isFinished: false,
    isResting: false,
    currentRound: 0,
    elapsedSeconds: 0,
    remainingSeconds: 0,
  });

  const displayTime = timerConfig.mode === "stopwatch" ? timerState.elapsedSeconds : timerState.remainingSeconds;
  const displayTimeStr = formatDuration(displayTime);

  const setTimerConfig = useCallback((config: Partial<TimerConfig>) => {
    setTimerConfigState((prev) => ({ ...prev, ...config }));
  }, []);

  const hydrateFromState = useCallback((s: ServerTimerState) => {
    // 未开始过（空闲态）：保持初始状态，不水合（空闲页 VRT 基线不变）。
    if (s.started !== true) return;

    const nextConfig = readHydratedConfig(s, timerConfigRef.current);
    const elapsed = typeof s.elapsed === "number" && s.elapsed > 0 ? Math.floor(s.elapsed) : 0;
    const serverFinished = s.is_finished === true;

    const applied = applyElapsed(
      {
        isRunning: false,
        isPaused: s.is_paused === true,
        isFinished: serverFinished,
        isResting: false,
        currentRound: 0,
        elapsedSeconds: elapsed,
        remainingSeconds: 0,
      },
      elapsed,
      nextConfig,
    );
    const finished = serverFinished || applied.isFinished;

    // 暂停时 elapsedRef 冻结；运行中由 startTimeRef 从服务端墙钟继续推进。
    elapsedRef.current = elapsed;
    startTimeRef.current = Date.now() - elapsed * 1000;
    timerConfigRef.current = nextConfig;
    setTimerConfigState(nextConfig);
    setTimerState({
      ...applied,
      isRunning: s.is_running === true && !finished,
      isPaused: s.is_paused === true,
      isFinished: finished,
      isResting: finished ? false : applied.isResting,
      currentRound: finished && nextConfig.loopCount > 0 ? nextConfig.loopCount : applied.currentRound,
      elapsedSeconds: elapsed,
      remainingSeconds: finished ? 0 : applied.remainingSeconds,
    });
  }, []);

  const start = useCallback(async (habitId?: number) => {
    if (timerState.isFinished) {
      await reset();
      return;
    }

    sessionRecordedRef.current = false;
    elapsedRef.current = 0;
    startTimeRef.current = Date.now();

    setTimerState((prev) => {
      const base = applyElapsed({ ...prev, isFinished: false }, 0, timerConfig);
      return {
        ...base,
        isRunning: true,
        isPaused: false,
        isFinished: false,
        isResting: false,
      };
    });

    try {
      await apiClientRef.current.startTimer(habitId, {
        mode: timerConfig.mode,
        workDuration: timerConfig.workDuration,
        restDuration: timerConfig.restDuration,
        loopCount: timerConfig.loopCount,
      });
    } catch (e) {
      logError(`启动计时失败: ${e}`);
    }
  }, [timerConfig, timerState.isFinished]);

  const pause = useCallback(async () => {
    // 先冻结当前累计已用秒数，暂停期间不再推进。
    const frozen = startTimeRef.current > 0
      ? Math.max(0, Math.floor((Date.now() - startTimeRef.current) / 1000))
      : elapsedRef.current;
    elapsedRef.current = frozen;
    setTimerState((prev) => ({ ...applyElapsed(prev, frozen, timerConfig), isPaused: true }));
    try {
      await apiClientRef.current.pauseTimer();
    } catch (e) {
      logError(`暂停计时失败: ${e}`);
      throw e;
    }
  }, [timerConfig]);

  const resume = useCallback(async (habitId?: number) => {
    if (intervalRef.current !== null) {
      clearInterval(intervalRef.current);
      intervalRef.current = null;
    }
    // 从冻结的累计秒数续上，而不是从 0 重新计数。
    startTimeRef.current = Date.now() - elapsedRef.current * 1000;
    setTimerState((prev) => ({ ...prev, isPaused: false, isRunning: true }));
    try {
      await apiClientRef.current.resumeTimer(habitId);
    } catch (e) {
      logError(`恢复计时失败: ${e}`);
      throw e;
    }
  }, []);

  const reset = useCallback(async () => {
    setTimerState({
      isRunning: false,
      isPaused: false,
      isFinished: false,
      isResting: false,
      currentRound: 0,
      elapsedSeconds: 0,
      remainingSeconds: timerConfig.workDuration,
    });
    sessionRecordedRef.current = false;
    startTimeRef.current = 0;
    elapsedRef.current = 0;

    try {
      await apiClientRef.current.resetTimer();
    } catch (e) {
      logError(`重置计时失败: ${e}`);
      throw e;
    }
  }, [timerConfig.workDuration]);

  const finish = useCallback(async (): Promise<{ elapsed_seconds: number }> => {
    try {
      const result = await apiClientRef.current.finishTimer();
      logSuccess(`✓ 已计入今日统计: ${formatDuration(result.elapsed_seconds)}`);

      setTimerState({
        isRunning: false,
        isPaused: false,
        isFinished: false,
        currentRound: 0,
        elapsedSeconds: 0,
        remainingSeconds: timerConfig.workDuration,
        isResting: false,
      });
      sessionRecordedRef.current = false;
      startTimeRef.current = 0;
      elapsedRef.current = 0;

      return result;
    } catch (e) {
      logError(`结束计时失败: ${e}`);
      throw e;
    }
  }, [timerConfig.workDuration]);

  const skipToNext = useCallback(() => {
    if (timerConfig.mode !== "countdown" || !timerState.isRunning) return;

    const current = startTimeRef.current > 0
      ? Math.max(0, Math.floor((Date.now() - startTimeRef.current) / 1000))
      : elapsedRef.current;
    const next = nextBoundaryElapsed(
      current,
      timerConfig.workDuration,
      timerConfig.restDuration,
      timerConfig.loopCount,
    );
    elapsedRef.current = next;
    startTimeRef.current = Date.now() - next * 1000;
    setTimerState((prev) => applyElapsed(prev, next, timerConfig));
  }, [timerConfig, timerState.isRunning]);

  // 挂载时从服务端水合计时状态（窗口重建后不再显示「停止、0 秒」）。
  useEffect(() => {
    let cancelled = false;
    const load = async () => {
      try {
        const client = apiClientRef.current;
        if (!client || typeof client.getState !== "function") return;
        const state = await client.getState();
        if (!cancelled && state) hydrateFromState(state);
      } catch (e) {
        logError(`水合计时状态失败: ${e}`);
      }
    };
    void load();
    return () => {
      cancelled = true;
    };
  }, [hydrateFromState]);

  useEffect(() => {
    if (typeof document === "undefined") return;
    const handleVisibilityChange = () => {
      setIsVisible(document.visibilityState !== "hidden");
    };
    handleVisibilityChange();
    document.addEventListener("visibilitychange", handleVisibilityChange);
    return () => {
      document.removeEventListener("visibilitychange", handleVisibilityChange);
    };
  }, []);

  useEffect(() => {
    if (!active || !isVisible || !timerState.isRunning || timerState.isPaused || timerState.isFinished) {
      wasTickingRef.current = false;
      if (intervalRef.current !== null) {
        clearInterval(intervalRef.current);
        intervalRef.current = null;
      }
      return;
    }

    let cancelled = false;

    const tick = () => {
      if (cancelled) return;
      const wallElapsed = Math.max(0, Math.floor((Date.now() - startTimeRef.current) / 1000));
      elapsedRef.current = wallElapsed;
      setTimerState((prev) => applyElapsed(prev, wallElapsed, timerConfig));
    };

    // 从不可见/未激活/暂停恢复时立即按 wall clock 追一次，之后按 1 Hz 推进。
    if (!wasTickingRef.current) {
      wasTickingRef.current = true;
      tick();
    }
    intervalRef.current = window.setInterval(tick, 1000);

    return () => {
      cancelled = true;
      if (intervalRef.current !== null) {
        clearInterval(intervalRef.current);
        intervalRef.current = null;
      }
    };
  }, [active, isVisible, timerState.isRunning, timerState.isPaused, timerState.isFinished, timerConfig]);

  return {
    timerConfig,
    isRunning: timerState.isRunning,
    isPaused: timerState.isPaused,
    isFinished: timerState.isFinished,
    isResting: timerState.isResting,
    currentRound: timerState.currentRound,
    elapsedSeconds: timerState.elapsedSeconds,
    remainingSeconds: timerState.remainingSeconds,
    displayTime: displayTimeStr,
    setTimerConfig,
    start,
    pause,
    resume,
    reset,
    skipToNext,
    finish,
  };
};
