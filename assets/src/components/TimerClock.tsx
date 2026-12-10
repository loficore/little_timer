/**
 * 计时时钟显示区域（叶组件）
 * 把每秒变化的显示值隔离在最小子树内：计时运行时只有这里随秒数重渲染，
 * 模式选择、配置面板等兄弟子树不受影响。
 */

import type { FunctionalComponent, Ref } from "preact";
import { memo } from "preact/compat";
import { SevenSegmentDisplay } from "./SevenSegmentDisplay";

/** 时间显示风格 */
export type TimeDisplayStyle = "classic" | "seven_segment";

interface TimerClockProps {
  /** 当前要显示的时间串，如 "02:03" */
  value: string;
  /** 时间显示风格 */
  style: TimeDisplayStyle;
  /** 计时状态对应的 class（运行 / 休息 / 完成） */
  stateClass: string;
  /** 外层玻璃容器 ref（由 TimerPage 持有，finish 闪烁依赖它） */
  containerRef?: Ref<HTMLDivElement>;
}

export const TimerClock: FunctionalComponent<TimerClockProps> = memo(({
  value,
  style,
  stateClass,
  containerRef,
}) => (
  <div ref={containerRef} data-testid="timer-display" className="my-clock-glass mb-3 sm:mb-4">
    <div className={`text-[clamp(2.8rem,14vw,8rem)] leading-none font-mono font-semibold time-transition flex items-center justify-center ${style === "seven_segment" ? "time-style-seven-segment" : "time-style-classic"} ${stateClass}`}>
      {style === "seven_segment" ? (
        <SevenSegmentDisplay value={value} />
      ) : (
        <span className="time-value-swap">
          {value.split(":").map((part, i, arr) => (
            <span key={i}>
              {part}
              {i < arr.length - 1 && <span className="time-classic-colon">:</span>}
            </span>
          ))}
        </span>
      )}
    </div>
  </div>
));

TimerClock.displayName = "TimerClock";
