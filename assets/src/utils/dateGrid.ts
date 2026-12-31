/**
 * 月视图日期网格工具（本地时区）。
 *
 * 网格以周一为一周起始，固定输出 6 周 × 7 天 = 42 个 `YYYY-MM-DD`，
 * 含当月前后的补齐日期，便于日历视图稳定渲染 6 行。
 */

/** 本地时区的 `YYYY-MM-DD`。 */
export function toDateString(d: Date): string {
  const year = d.getFullYear();
  const month = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${year}-${month}-${day}`;
}

/**
 * 生成某年某月的 42 天日期网格（周一开头）。
 *
 * @param year 完整年份，如 2026
 * @param month 月份 1-12
 */
export function monthGrid(year: number, month: number): string[] {
  const first = new Date(year, month - 1, 1);
  // 周一 = 0 … 周日 = 6
  const offset = (first.getDay() + 6) % 7;
  const start = new Date(year, month - 1, 1 - offset);
  const days: string[] = [];
  for (let i = 0; i < 42; i++) {
    days.push(
      toDateString(
        new Date(start.getFullYear(), start.getMonth(), start.getDate() + i),
      ),
    );
  }
  return days;
}
