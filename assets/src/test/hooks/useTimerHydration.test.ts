import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, act } from "@testing-library/preact";
import { useTimer } from "../../hooks/useTimer";
import type { TimerState as ServerTimerState } from "../../types/api";

const serverState: { value: Partial<ServerTimerState> } = { value: {} };

vi.mock("../../utils/apiClientSingleton", () => ({
  getAPIClient: vi.fn(() => ({
    getState: vi.fn(() => Promise.resolve(serverState.value)),
    startTimer: vi.fn().mockResolvedValue({ status: "started" }),
    pauseTimer: vi.fn().mockResolvedValue({ status: "paused" }),
    resumeTimer: vi.fn().mockResolvedValue({ status: "started" }),
    resetTimer: vi.fn().mockResolvedValue({ status: "reset" }),
    finishTimer: vi.fn().mockResolvedValue({ elapsed_seconds: 1500 }),
  })),
}));

vi.mock("../../utils/logger", () => ({
  logSuccess: vi.fn(),
  logError: vi.fn(),
}));

/** 拼一份服务端 /api/state 快照，缺省为未开始。 */
const makeState = (patch: Partial<ServerTimerState>): Partial<ServerTimerState> => ({
  time: 0,
  elapsed: 0,
  mode: "countdown",
  is_running: false,
  is_finished: false,
  in_rest: false,
  loop_remaining: 0,
  loop_total: 0,
  rest_remaining: 0,
  timezone: 0,
  is_paused: true,
  started: false,
  work_duration: 1500,
  rest_duration: 300,
  loop_count: 0,
  ...patch,
});

/** 让挂载时的 getState() promise 与随后的渲染都 flush 完。 */
const flushHydration = async () => {
  await act(async () => {
    await Promise.resolve();
  });
};

describe("useTimer 水合（服务端 /api/state）", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    serverState.value = makeState({});
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it("运行中：水合 elapsed / remaining / round / displayTime", async () => {
    serverState.value = makeState({
      started: true,
      is_running: true,
      is_paused: false,
      elapsed: 120,
      mode: "countdown",
      work_duration: 1500,
      rest_duration: 300,
      loop_count: 0,
    });

    const { result } = renderHook(() => useTimer());
    await flushHydration();

    expect(result.current.isRunning).toBe(true);
    expect(result.current.isPaused).toBe(false);
    expect(result.current.elapsedSeconds).toBe(120);
    expect(result.current.remainingSeconds).toBe(1380);
    expect(result.current.currentRound).toBe(1);
    expect(result.current.displayTime).toBe("23:00");
  });

  it("暂停：isPaused=true、isRunning=false、elapsed 冻结", async () => {
    serverState.value = makeState({
      started: true,
      is_running: false,
      is_paused: true,
      elapsed: 120,
      mode: "countdown",
      work_duration: 1500,
      rest_duration: 300,
      loop_count: 0,
    });

    const { result } = renderHook(() => useTimer());
    await flushHydration();

    expect(result.current.isPaused).toBe(true);
    expect(result.current.isRunning).toBe(false);
    expect(result.current.elapsedSeconds).toBe(120);

    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(result.current.elapsedSeconds).toBe(120);
  });

  it("未开始（started=false）：保持既有初始状态（VRT 基线不变）", async () => {
    serverState.value = makeState({
      started: false,
      is_running: false,
      is_paused: true,
      elapsed: 0,
      mode: "countdown",
      work_duration: 1500,
    });

    const { result } = renderHook(() => useTimer());
    await flushHydration();

    expect(result.current.isRunning).toBe(false);
    expect(result.current.isPaused).toBe(false);
    expect(result.current.remainingSeconds).toBe(0);
    expect(result.current.currentRound).toBe(0);
    expect(result.current.elapsedSeconds).toBe(0);
  });

  it("水合后继续走表：从服务端墙钟续上（120 → 125）", async () => {
    serverState.value = makeState({
      started: true,
      is_running: true,
      is_paused: false,
      elapsed: 120,
      mode: "countdown",
      work_duration: 1500,
      rest_duration: 300,
      loop_count: 0,
    });

    const { result } = renderHook(() => useTimer());
    await flushHydration();
    expect(result.current.elapsedSeconds).toBe(120);

    act(() => {
      vi.advanceTimersByTime(5000);
    });

    expect(result.current.elapsedSeconds).toBe(125);
    expect(result.current.remainingSeconds).toBe(1375);
  });
});
