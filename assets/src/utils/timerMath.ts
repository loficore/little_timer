/**
 * 倒计时数学：由「累计已用秒数 + 配置」派生显示状态。
 *
 * 这里的 {@link deriveCountdown} 是倒计时语义的唯一权威实现：运行中的 1 Hz
 * tick、窗口重建后的服务端水合、以及跳阶段都从同一套阶段模型出发，避免
 * 多处各算一套导致对不上。保持纯函数（无 React / DOM 依赖），可直接单测。
 */

/** 倒计时派生结果。 */
export interface CountdownDerivation {
  /** 当前循环轮次（从 1 开始；未开始/无工作时长为 0）。 */
  currentRound: number;
  /** 当前是否处于休息阶段。 */
  isResting: boolean;
  /** 当前阶段剩余秒数（已结束时为 0）。 */
  remainingSeconds: number;
  /** 倒计时是否已自然结束。 */
  isFinished: boolean;
}

/**
 * 规范化输入：向下取整并夹到非负。
 *
 * @param value 原始输入。
 * @returns 非负整数。
 */
const normalize = (value: number): number => {
  if (!Number.isFinite(value) || value <= 0) return 0;
  return Math.floor(value);
};

/**
 * 是否存在休息阶段。
 *
 * 单轮（loopCount === 1）或没有休息时长时，轮次之间没有休息。
 *
 * @param rest 休息时长（秒）。
 * @param loopCount 循环次数（0 = 不限）。
 * @returns 是否进入休息阶段。
 */
const hasRestPhase = (rest: number, loopCount: number): boolean => loopCount !== 1 && rest > 0;

/**
 * 轮次周期：工作时长 + 休息时长（无休息阶段时等于工作时长）。
 *
 * @param work 工作时长（秒）。
 * @param rest 休息时长（秒）。
 * @param loopCount 循环次数（0 = 不限）。
 * @returns 单个轮次周期的秒数。
 */
const cycleLength = (work: number, rest: number, loopCount: number): number =>
  hasRestPhase(rest, loopCount) ? work + rest : work;

/**
 * 由累计已用秒数派生倒计时的显示状态。
 *
 * 语义：
 * - `loopCount === 1` 或 `restDuration <= 0`：无休息阶段；`round = floor(elapsed/work)+1`，
 *   `remaining = work - (elapsed % work)`；`loopCount > 0 && elapsed >= work*loopCount`
 *   时结束（`remaining=0`、`currentRound=loopCount`）。
 * - 其余（无限循环，或多轮且带休息）：`cycle = work + rest`，
 *   `round = floor(elapsed/cycle)+1`，`into = elapsed % cycle`；`into < work` 为工作阶段，
 *   否则为休息阶段；有限循环超过轮次即结束，最后一轮没有休息阶段。
 * - `workDuration <= 0` 时全部归零、不报结束（防御）。
 *
 * @param elapsedSeconds 累计已用秒数（含多轮，暂停时冻结）。
 * @param workDuration 工作阶段时长（秒）。
 * @param restDuration 每轮休息时长（秒）。
 * @param loopCount 循环次数，0 表示不限。
 * @returns 派生结果。
 */
export function deriveCountdown(
  elapsedSeconds: number,
  workDuration: number,
  restDuration: number,
  loopCount: number,
): CountdownDerivation {
  const work = normalize(workDuration);
  const rest = normalize(restDuration);
  const loops = normalize(loopCount);
  const elapsed = normalize(elapsedSeconds);

  // 无工作时长：无法派生倒计时，全部归零（不报结束）。
  if (work <= 0) {
    return { currentRound: 0, isResting: false, remainingSeconds: 0, isFinished: false };
  }

  // 无休息阶段：轮次内只有工作倒计时。
  if (!hasRestPhase(rest, loops)) {
    if (loops > 0 && elapsed >= work * loops) {
      return { currentRound: loops, isResting: false, remainingSeconds: 0, isFinished: true };
    }
    const currentRound = Math.floor(elapsed / work) + 1;
    return {
      currentRound,
      isResting: false,
      remainingSeconds: work - (elapsed % work),
      isFinished: false,
    };
  }

  // 带休息阶段（无限循环或多轮）。
  const cycle = work + rest;
  const currentRound = Math.floor(elapsed / cycle) + 1;
  const into = elapsed % cycle;
  const isResting = into >= work;

  // 超出总轮次（只能出现在浮点/边界外推的情况）。
  if (loops > 0 && currentRound > loops) {
    return { currentRound: loops, isResting: false, remainingSeconds: 0, isFinished: true };
  }
  // 最后一轮没有休息阶段：走到该轮工作结束即整体结束。
  if (loops > 0 && currentRound === loops && isResting) {
    return { currentRound: loops, isResting: false, remainingSeconds: 0, isFinished: true };
  }

  return {
    currentRound,
    isResting,
    remainingSeconds: isResting ? cycle - into : work - into,
    isFinished: false,
  };
}

/**
 * 计算「跳过到下一个阶段边界」应落入的累计已用秒数。
 *
 * 工作阶段结束 → 进入休息（或下一轮工作）；休息阶段结束 → 进入下一轮工作。
 * 与 {@link deriveCountdown} 共用同一套阶段模型；已经结束或已处于最后
 * 边界时返回当前已用秒数（不再推进）。
 *
 * @param elapsedSeconds 当前累计已用秒数。
 * @param workDuration 工作阶段时长（秒）。
 * @param restDuration 每轮休息时长（秒）。
 * @param loopCount 循环次数，0 表示不限。
 * @returns 下一个阶段边界的累计已用秒数。
 */
export function nextBoundaryElapsed(
  elapsedSeconds: number,
  workDuration: number,
  restDuration: number,
  loopCount: number,
): number {
  const work = normalize(workDuration);
  const rest = normalize(restDuration);
  const loops = normalize(loopCount);
  const elapsed = normalize(elapsedSeconds);
  const current = deriveCountdown(elapsed, work, rest, loops);

  if (work <= 0 || current.isFinished) return elapsed;

  const cycle = cycleLength(work, rest, loops);
  const round = Math.floor(elapsed / cycle) + 1;
  const into = elapsed % cycle;

  if (!hasRestPhase(rest, loops)) {
    return round * work;
  }
  return into < work ? (round - 1) * cycle + work : round * cycle;
}
