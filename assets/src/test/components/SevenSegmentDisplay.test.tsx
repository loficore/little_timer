import { describe, it, expect } from "vitest";
import { render, screen } from "@testing-library/preact";
import { SevenSegmentDisplay } from "../../components/SevenSegmentDisplay";

describe("SevenSegmentDisplay", () => {
  it("应该渲染显示值", () => {
    render(<SevenSegmentDisplay value="12:30" />);

    const display = screen.getByRole("img");
    expect(display).toBeDefined();
  });

  it("应该设置正确的 aria-label", () => {
    render(<SevenSegmentDisplay value="12:30" />);

    const display = screen.getByRole("img");
    expect(display.getAttribute("aria-label")).toBe("12:30");
  });

  it("应该渲染冒号字符", () => {
    render(<SevenSegmentDisplay value="12:30" />);

    const display = screen.getByRole("img");
    expect(display.innerHTML).toContain("seven-segment-colon");
  });

  it("应该应用自定义 className", () => {
    render(<SevenSegmentDisplay value="00:00" className="custom-class" />);

    const display = screen.getByRole("img");
    expect(display.className).toContain("custom-class");
  });

  it("应该包含默认 className", () => {
    render(<SevenSegmentDisplay value="00:00" />);

    const display = screen.getByRole("img");
    expect(display.className).toContain("seven-segment-display");
  });

  it("应该处理空字符串", () => {
    const { container } = render(<SevenSegmentDisplay value="" />);

    expect(container.firstChild).toBeDefined();
  });

  it("应该为每个字符创建 SevenSegmentDigit", () => {
    render(<SevenSegmentDisplay value="AB" />);

    const display = screen.getByRole("img");
    const digits = display.querySelectorAll(".seven-segment-char");
    expect(digits.length).toBe(2);
  });

  it("应该渲染数字0-9的segments", () => {
    render(<SevenSegmentDisplay value="0" />);

    const display = screen.getByRole("img");
    const segments = display.querySelectorAll(".seven-segment-seg.is-on");
    expect(segments.length).toBe(6);
  });

  it("应该渲染数字1的segments", () => {
    render(<SevenSegmentDisplay value="1" />);

    const display = screen.getByRole("img");
    const segments = display.querySelectorAll(".seven-segment-seg.is-on");
    expect(segments.length).toBe(2);
  });

  it("数字变化时复用同一位置的 DOM 节点（key 稳定）", () => {
    const { container, rerender } = render(<SevenSegmentDisplay value="00:05" />);
    const charsBefore = Array.from(container.querySelectorAll(".seven-segment-char"));
    expect(charsBefore).toHaveLength(5);

    rerender(<SevenSegmentDisplay value="00:04" />);
    const charsAfter = Array.from(container.querySelectorAll(".seven-segment-char"));

    expect(charsAfter).toHaveLength(5);
    // 修复前 key 是 `${char}-${index}`，末位 '5'→'4' 会换 key → 节点被重建 → 这条红。
    expect(charsAfter[4]).toBe(charsBefore[4]);
    // 未变的位也必须复用。
    expect(charsAfter[0]).toBe(charsBefore[0]);
  });

  it("从 59:59 切到 1:00:00 渲染 7 个字符位且不抛错", () => {
    const { container, rerender } = render(<SevenSegmentDisplay value="59:59" />);

    expect(() => rerender(<SevenSegmentDisplay value="1:00:00" />)).not.toThrow();

    const chars = container.querySelectorAll(".seven-segment-char");
    expect(chars).toHaveLength(7);
  });
});
