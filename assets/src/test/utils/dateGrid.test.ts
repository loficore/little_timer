import { describe, it, expect } from "vitest";
import { monthGrid, toDateString } from "../../utils/dateGrid";

describe("dateGrid", () => {
  it("monthGrid(2026, 12) 返回 42 天且首尾周一补齐正确", () => {
    const grid = monthGrid(2026, 12);
    expect(grid).toHaveLength(42);
    // 2026-12-01 是周二，周一开头的网格从 2026-11-30 开始
    expect(grid[0]).toBe("2026-11-30");
    expect(grid[41]).toBe("2027-01-10");
    expect(grid).toContain("2026-12-01");
    expect(grid).toContain("2026-12-31");
    // 连续且无重复
    expect(new Set(grid).size).toBe(42);
  });

  it("toDateString 使用本地时区的年月日", () => {
    expect(toDateString(new Date(2026, 11, 31, 23, 59))).toBe("2026-12-31");
    expect(toDateString(new Date(2026, 0, 1, 0, 0))).toBe("2026-01-01");
    expect(toDateString(new Date(2026, 8, 5, 12, 0))).toBe("2026-09-05");
  });
});
