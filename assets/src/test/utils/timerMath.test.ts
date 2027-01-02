import { describe, it, expect } from "vitest";
import { deriveCountdown } from "../../utils/timerMath";

describe("deriveCountdown", () => {
  it("单轮倒计时：elapsed 0 时剩余等于工作时长", () => {
    expect(deriveCountdown(0, 1500, 300, 1)).toEqual({
      currentRound: 1,
      isResting: false,
      remainingSeconds: 1500,
      isFinished: false,
    });
  });

  it("单轮倒计时：走完工作时长即结束", () => {
    expect(deriveCountdown(1500, 1500, 300, 1).isFinished).toBe(true);
  });

  it("多轮带休息：工作结束后进入休息阶段", () => {
    const d = deriveCountdown(1500, 1500, 300, 3);
    expect(d.isResting).toBe(true);
    expect(d.remainingSeconds).toBe(300);
    expect(d.currentRound).toBe(1);
  });

  it("多轮带休息：休息结束后进入下一轮", () => {
    const d = deriveCountdown(1800, 1500, 300, 3);
    expect(d.isResting).toBe(false);
    expect(d.currentRound).toBe(2);
    expect(d.remainingSeconds).toBe(1500);
  });

  it("最后一轮没有休息阶段", () => {
    // 3 轮：r1[0,1500) r1休息[1500,1800) r2[1800,3300) r2休息[3300,3600) r3[3600,5100) → 5100 结束
    const d = deriveCountdown(5100, 1500, 300, 3);
    expect(d.isFinished).toBe(true);
    expect(d.currentRound).toBe(3);
    expect(d.remainingSeconds).toBe(0);
  });

  it("最后一轮的工作阶段仍正常倒计时（不会误判成休息）", () => {
    const d = deriveCountdown(4700, 1500, 300, 3); // r3[3600,5100) 内，已走 1100
    expect(d.isResting).toBe(false);
    expect(d.currentRound).toBe(3);
    expect(d.remainingSeconds).toBe(400);
  });

  it("无限循环永不结束", () => {
    expect(deriveCountdown(999999, 1500, 300, 0).isFinished).toBe(false);
  });

  it("工作时长为 0 时不崩", () => {
    expect(deriveCountdown(10, 0, 0, 0).remainingSeconds).toBe(0);
  });
});
