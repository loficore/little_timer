import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent } from "@testing-library/preact";

vi.mock("../../../utils/i18n", () => ({
  t: (key: string) => key,
}));

import { RecurrenceEditor } from "../../../components/Tasks/RecurrenceEditor";

describe("RecurrenceEditor", () => {
  const cases: Array<[string, string]> = [
    ["daily", "FREQ=DAILY;INTERVAL=1"],
    ["weekday", "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"],
    ["weekly", "FREQ=WEEKLY;INTERVAL=1"],
    ["monthly", "FREQ=MONTHLY;INTERVAL=1"],
    ["yearly", "FREQ=YEARLY;INTERVAL=1"],
  ];

  it.each(cases)("预设 %s 输出准确的 RRULE", (preset, expected) => {
    const onChange = vi.fn();
    render(<RecurrenceEditor value="" onChange={onChange} />);

    fireEvent.change(screen.getByTestId("recurrence-preset"), {
      target: { value: preset },
    });

    expect(onChange).toHaveBeenCalledWith(expected);
  });

  it("选择无时清空规则", () => {
    const onChange = vi.fn();
    render(
      <RecurrenceEditor value="FREQ=DAILY;INTERVAL=1" onChange={onChange} />,
    );

    fireEvent.change(screen.getByTestId("recurrence-preset"), {
      target: { value: "none" },
    });

    expect(onChange).toHaveBeenCalledWith("");
  });

  it("自定义预设允许直接输入 RRULE", () => {
    const onChange = vi.fn();
    render(<RecurrenceEditor value="" onChange={onChange} />);

    fireEvent.change(screen.getByTestId("recurrence-preset"), {
      target: { value: "custom" },
    });
    fireEvent.input(screen.getByTestId("recurrence-custom"), {
      target: { value: "FREQ=WEEKLY;BYDAY=MO" },
    });

    expect(onChange).toHaveBeenLastCalledWith("FREQ=WEEKLY;BYDAY=MO");
  });

  it("从已有预设切换到自定义时保持自定义模式并可继续输入", () => {
    const onChange = vi.fn();
    render(
      <RecurrenceEditor value="FREQ=DAILY;INTERVAL=1" onChange={onChange} />,
    );

    fireEvent.change(screen.getByTestId("recurrence-preset"), {
      target: { value: "custom" },
    });

    expect(
      (screen.getByTestId("recurrence-preset") as HTMLSelectElement).value,
    ).toBe("custom");
    const input = screen.getByTestId("recurrence-custom") as HTMLInputElement;
    expect(input.value).toBe("FREQ=DAILY;INTERVAL=1");

    fireEvent.input(input, {
      target: { value: "FREQ=WEEKLY;BYDAY=MO" },
    });
    expect(onChange).toHaveBeenLastCalledWith("FREQ=WEEKLY;BYDAY=MO");
  });

  it("非预设规则默认进入自定义模式并回显", () => {
    render(
      <RecurrenceEditor value="FREQ=DAILY;INTERVAL=2" onChange={vi.fn()} />,
    );

    expect(
      (screen.getByTestId("recurrence-preset") as HTMLSelectElement).value,
    ).toBe("custom");
    expect(
      (screen.getByTestId("recurrence-custom") as HTMLInputElement).value,
    ).toBe("FREQ=DAILY;INTERVAL=2");
  });
});
