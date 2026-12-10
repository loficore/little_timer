/**
 * 七段数码管显示组件
 * 将字符串按字符渲染为经典电子钟风格的七段数码管
 */

import type { FunctionalComponent } from "preact";
import { memo } from "preact/compat";
import { useMemo } from "preact/hooks";

/** 七段数码管段位标识 */
type Segment = "a" | "b" | "c" | "d" | "e" | "f" | "g";

/** 数字/符号到段位集合的映射表 */
const DIGIT_SEGMENTS: Record<string, Segment[]> = {
  "0": ["a", "b", "c", "d", "e", "f"],
  "1": ["b", "c"],
  "2": ["a", "b", "d", "e", "g"],
  "3": ["a", "b", "c", "d", "g"],
  "4": ["b", "c", "f", "g"],
  "5": ["a", "c", "d", "f", "g"],
  "6": ["a", "c", "d", "e", "f", "g"],
  "7": ["a", "b", "c"],
  "8": ["a", "b", "c", "d", "e", "f", "g"],
  "9": ["a", "b", "c", "d", "f", "g"],
  "-": ["g"],
};

interface SevenSegmentDisplayProps {
  /** 要显示的字符串（支持数字、冒号 "-"） */
  value: string;
  /** 自定义 className */
  className?: string;
}

const SEGMENT_ORDER: Segment[] = ["a", "b", "c", "d", "e", "f", "g"];

interface SevenSegmentDigitProps {
  /** 当前字符 */
  char: string;
  /** 该字符对应要点亮的段位 */
  onSegments: Segment[];
}

const SevenSegmentDigit: FunctionalComponent<SevenSegmentDigitProps> = memo(({ char, onSegments }) => {
  if (char === ":") {
    return (
      <span className="seven-segment-char seven-segment-colon" aria-hidden="true">
        <span className="seven-segment-dot seven-segment-dot-top" />
        <span className="seven-segment-dot seven-segment-dot-bottom" />
      </span>
    );
  }

  return (
    <span className="seven-segment-char" aria-hidden="true">
      {SEGMENT_ORDER.map((segment) => (
        <span
          key={segment}
          className={`seven-segment-seg seven-segment-${segment} ${onSegments.includes(segment) ? "is-on" : ""}`}
        />
      ))}
    </span>
  );
});

export const SevenSegmentDisplay: FunctionalComponent<SevenSegmentDisplayProps> = memo(({ value, className = "" }) => {
  const digits = useMemo(() => Array.from(value), [value]);
  // 段位映射在 map 之外一次算好：Hook 数量只随组件本身变化，
  // 不随字符数（59:59 → 1:00:00）变化。
  const digitSegments = useMemo(
    () => digits.map((char) => DIGIT_SEGMENTS[char] ?? []),
    [digits]
  );

  return (
    <span className={`seven-segment-display ${className} is-active`} role="img" aria-label={value}>
      {digits.map((char, index) => (
        // key 按下标固定：同一位置的字符节点被复用，数字变化只打 class 补丁，
        // 不整块卸载重挂（7 个字符 span + 每字符 7 段）。
        <SevenSegmentDigit
          key={index}
          char={char}
          onSegments={digitSegments[index]}
        />
      ))}
    </span>
  );
});
