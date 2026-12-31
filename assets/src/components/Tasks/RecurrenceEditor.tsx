/**
 * RecurrenceEditor —— 重复规则编辑器（常用预设 + 自定义 RRULE）。
 *
 * 预设与 RRULE 字符串一一对应；不在预设表里的非空规则自动进入自定义模式，
 * 允许直接编辑 RRULE 文本。
 */

import { useEffect, useRef, useState } from "preact/hooks";
import { t } from "../../utils/i18n";

export const RECURRENCE_PRESETS = [
  { id: "none", labelKey: "tasks.recurrence_none", rule: "" },
  { id: "daily", labelKey: "tasks.recurrence_daily", rule: "FREQ=DAILY;INTERVAL=1" },
  {
    id: "weekday",
    labelKey: "tasks.recurrence_weekday",
    rule: "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR",
  },
  { id: "weekly", labelKey: "tasks.recurrence_weekly", rule: "FREQ=WEEKLY;INTERVAL=1" },
  { id: "monthly", labelKey: "tasks.recurrence_monthly", rule: "FREQ=MONTHLY;INTERVAL=1" },
  { id: "yearly", labelKey: "tasks.recurrence_yearly", rule: "FREQ=YEARLY;INTERVAL=1" },
  { id: "custom", labelKey: "tasks.recurrence_custom", rule: "" },
] as const;

export type RecurrencePresetId = (typeof RECURRENCE_PRESETS)[number]["id"];

export interface RecurrenceEditorProps {
  /** 当前 RRULE（空字符串表示不重复）。 */
  value: string;
  /** 规则变化回调；传入完整的 RRULE 字符串（无重复时为空串）。 */
  onChange: (rule: string) => void;
}

function presetOf(value: string): RecurrencePresetId | "custom" {
  if (!value) return "none";
  const found = RECURRENCE_PRESETS.find(
    (p) => p.id !== "custom" && p.rule === value,
  );
  return found ? found.id : "custom";
}

/** 重复规则编辑器：预设对应固定 RRULE，自定义模式直接编辑 RRULE 文本。 */
export function RecurrenceEditor({ value, onChange }: RecurrenceEditorProps) {
  const derived = presetOf(value);
  const [customMode, setCustomMode] = useState<boolean>(derived === "custom");
  const prevValueRef = useRef(value);

  useEffect(() => {
    // 只在 value 真正变化（外部回写或自定义输入）时同步模式；
    // 从预设切到「自定义」时 value 未变，不能把 customMode 重置回预设。
    if (value === prevValueRef.current) return;
    prevValueRef.current = value;
    if (derived === "custom") setCustomMode(true);
    else if (derived !== "none") setCustomMode(false);
  }, [value, derived]);

  const showCustom = customMode || derived === "custom";
  const selected = showCustom ? "custom" : derived;

  const handlePresetChange = (next: RecurrencePresetId) => {
    if (next === "custom") {
      setCustomMode(true);
      return;
    }
    setCustomMode(false);
    const preset = RECURRENCE_PRESETS.find((p) => p.id === next);
    if (preset) onChange(preset.rule);
  };

  return (
    <div className="space-y-2" data-testid="recurrence-editor">
      <label className="block space-y-1.5">
        <span className="text-sm font-medium text-[var(--my-on-surface)]">
          {t("tasks.recurrence_preset")}
        </span>
        <select
          className="my-select w-full"
          data-testid="recurrence-preset"
          value={selected}
          onChange={(e) =>
            handlePresetChange(
              (e.currentTarget as HTMLSelectElement).value as RecurrencePresetId,
            )
          }
        >
          {RECURRENCE_PRESETS.map((p) => (
            <option key={p.id} value={p.id}>
              {t(p.labelKey)}
            </option>
          ))}
        </select>
      </label>

      {showCustom && (
        <label className="block space-y-1.5">
          <span className="text-sm font-medium text-[var(--my-on-surface)]">
            {t("tasks.recurrence_custom")}
          </span>
          <input
            className="my-input w-full"
            data-testid="recurrence-custom"
            value={value}
            placeholder={t("tasks.recurrence_custom_placeholder")}
            onInput={(e) =>
              onChange((e.currentTarget as HTMLInputElement).value)
            }
          />
        </label>
      )}
    </div>
  );
}
