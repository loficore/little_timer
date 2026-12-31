/**
 * TaskEditModal —— 待办任务编辑弹窗。
 *
 * 字段：标题 / 备注 / 项目 / 标签 / 截止 / 排期起止 / 估时 / 4 维评分 /
 * 依赖任务 / 重复规则 / 子任务增改删。
 *
 * 底部只有一个 primary「保存」：
 *   删除子任务 → 修改子任务（子任务自己的 version）→ 新增子任务 →
 *   updateTask(父任务，仅提交改动字段 + 父任务 version)。
 * 409 时重新拉取最新任务、展示冲突横幅并通知列表刷新，不自动重发。
 */

import { useEffect, useMemo, useState } from "preact/hooks";
import type { ProjectDTO, SubtaskDTO, TagDTO, TaskDTO, TaskPatch } from "../../types/tasks";
import { getAPIClient } from "../../utils/apiClientSingleton";
import { VersionConflictError } from "../../utils/apiClient";
import { t } from "../../utils/i18n";
import { Modal } from "../common/Modal";
import { ScoreFields, type ScoreValues } from "../settings/ScoreFields";
import { RecurrenceEditor } from "./RecurrenceEditor";

export interface TaskEditModalProps {
  task: TaskDTO;
  projects: ProjectDTO[];
  tags: TagDTO[];
  onClose: () => void;
  /** 保存成功或冲突刷新后的回调（通知列表重新拉取）。 */
  onSaved?: () => void;
}

interface Fields {
  title: string;
  notes: string;
  projectId: number | null;
  dueDate: string;
  scheduledStart: string;
  scheduledEnd: string;
  estimatedMinutes: number;
  recurrenceRule: string;
}

interface DraftSubtask {
  id?: number;
  version?: number;
  title: string;
  minutes: number;
}

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

/** unix 秒 → datetime-local 输入框的本地时间字符串（YYYY-MM-DDTHH:mm）。 */
function toLocalInput(sec: number | null | undefined): string {
  if (typeof sec !== "number") return "";
  const d = new Date(sec * 1000);
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(
    d.getHours(),
  )}:${pad2(d.getMinutes())}`;
}

/** datetime-local 字符串（本地时区）→ unix 秒；空或非法返回 null。 */
function fromLocalInput(value: string): number | null {
  if (!value) return null;
  const ms = new Date(value).getTime();
  if (Number.isNaN(ms)) return null;
  return Math.floor(ms / 1000);
}

function fieldsFrom(task: TaskDTO): Fields {
  return {
    title: task.title,
    notes: task.notes ?? "",
    projectId: task.project_id ?? null,
    dueDate: task.due_date ?? "",
    scheduledStart: toLocalInput(task.scheduled_start),
    scheduledEnd: toLocalInput(task.scheduled_end),
    estimatedMinutes: task.estimated_minutes ?? 0,
    recurrenceRule: task.recurrence_rule ?? "",
  };
}

function scoresFrom(task: TaskDTO): ScoreValues {
  return {
    priority_score: task.priority_score,
    urgency_score: task.urgency_score,
    energy_required: task.energy_required,
    context_tag: task.context_tag,
  };
}

function tagNamesFrom(task: TaskDTO): string[] {
  return (task.tags ?? []).map((tg) => tg.name);
}

function blockedByFrom(task: TaskDTO): number[] {
  return [...(task.blocked_by ?? [])];
}

function subtasksFrom(task: TaskDTO): DraftSubtask[] {
  return (task.subtasks ?? []).map((s: SubtaskDTO) => ({
    id: s.id,
    version: s.version,
    title: s.title,
    minutes: s.estimated_minutes,
  }));
}

function sameStringArray(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  const sortedA = [...a].sort();
  const sortedB = [...b].sort();
  return sortedA.every((v, i) => v === sortedB[i]);
}

function sameNumberSet(a: number[], b: number[]): boolean {
  if (a.length !== b.length) return false;
  const sortedA = [...a].sort((x, y) => x - y);
  const sortedB = [...b].sort((x, y) => x - y);
  return sortedA.every((v, i) => v === sortedB[i]);
}

function CloseIcon() {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      className="h-4 w-4"
      aria-hidden="true"
    >
      <path strokeLinecap="round" strokeLinejoin="round" d="M6 18 18 6M6 6l12 12" />
    </svg>
  );
}

/** 待办任务编辑弹窗（字段 / 子任务 / 依赖 / 重复规则 / 评分）。 */
export function TaskEditModal({
  task,
  projects,
  tags,
  onClose,
  onSaved,
}: TaskEditModalProps) {
  const [current, setCurrent] = useState<TaskDTO>(task);
  const [fields, setFields] = useState<Fields>(() => fieldsFrom(task));
  const [baseline, setBaseline] = useState<Fields>(() => fieldsFrom(task));
  const [scores, setScores] = useState<ScoreValues>(() => scoresFrom(task));
  const [baselineScores, setBaselineScores] = useState<ScoreValues>(() => scoresFrom(task));
  const [selectedTags, setSelectedTags] = useState<string[]>(() => tagNamesFrom(task));
  const [baselineTags, setBaselineTags] = useState<string[]>(() => tagNamesFrom(task));
  const [tagInput, setTagInput] = useState("");
  const [blockedBy, setBlockedBy] = useState<number[]>(() => blockedByFrom(task));
  const [baselineBlockedBy, setBaselineBlockedBy] = useState<number[]>(() => blockedByFrom(task));
  const [subtasks, setSubtasks] = useState<DraftSubtask[]>(() => subtasksFrom(task));
  const [subtaskBaseline, setSubtaskBaseline] = useState<DraftSubtask[]>(() => subtasksFrom(task));
  const [candidates, setCandidates] = useState<TaskDTO[]>([]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [conflict, setConflict] = useState<string | null>(null);

  // 依赖候选：当前任务以外的顶层任务（加载失败不阻塞编辑）。
  useEffect(() => {
    let cancelled = false;
    const api = getAPIClient();
    if (typeof api.listTasks !== "function") return undefined;
    void api
      .listTasks()
      .then((list) => {
        if (cancelled || !Array.isArray(list)) return;
        setCandidates(list.filter((item) => item.id !== task.id && !item.parent_id));
      })
      .catch(() => {
        /* 候选加载失败时仍允许编辑其他字段 */
      });
    return () => {
      cancelled = true;
    };
  }, [task.id]);

  const setField = <K extends keyof Fields>(key: K, value: Fields[K]) =>
    setFields((prev) => ({ ...prev, [key]: value }));

  const applyFresh = (fresh: TaskDTO) => {
    setCurrent(fresh);
    setFields(fieldsFrom(fresh));
    setBaseline(fieldsFrom(fresh));
    setScores(scoresFrom(fresh));
    setBaselineScores(scoresFrom(fresh));
    setSelectedTags(tagNamesFrom(fresh));
    setBaselineTags(tagNamesFrom(fresh));
    setTagInput("");
    setBlockedBy(blockedByFrom(fresh));
    setBaselineBlockedBy(blockedByFrom(fresh));
    setSubtasks(subtasksFrom(fresh));
    setSubtaskBaseline(subtasksFrom(fresh));
  };

  const parsedTagInput = tagInput
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);

  const effectiveTags = Array.from(new Set([...selectedTags, ...parsedTagInput]));

  const toggleTag = (name: string) => {
    setSelectedTags((prev) =>
      prev.includes(name) ? prev.filter((v) => v !== name) : [...prev, name],
    );
  };

  const baseById = new Map(
    subtaskBaseline.filter((s) => s.id !== undefined).map((s) => [s.id!, s]),
  );
  const deletedSubtasks = subtaskBaseline.filter(
    (s) => s.id !== undefined && !subtasks.some((row) => row.id === s.id),
  );
  const changedSubtasks = subtasks.filter((row) => {
    if (row.id === undefined) return false;
    const base = baseById.get(row.id);
    return !!base && (base.title !== row.title.trim() || base.minutes !== row.minutes);
  });
  const createdSubtasks = subtasks.filter(
    (row) => row.id === undefined && row.title.trim() !== "",
  );
  const blankExisting = subtasks.some(
    (row) => row.id !== undefined && row.title.trim() === "",
  );

  const candidateRows = useMemo(() => {
    const map = new Map<number, string>();
    for (const id of blockedBy) map.set(id, `#${id}`);
    for (const item of candidates) map.set(item.id, item.title);
    return Array.from(map, ([id, title]) => ({ id, title }));
  }, [candidates, blockedBy]);

  const buildPatch = (): TaskPatch | null => {
    const patch: TaskPatch = {};
    const title = fields.title.trim();
    if (title !== baseline.title) patch.title = title;
    if (fields.notes !== baseline.notes) patch.notes = fields.notes;
    if (fields.projectId !== baseline.projectId) patch.project_id = fields.projectId;
    if (!sameStringArray(effectiveTags, baselineTags)) patch.tags = effectiveTags;
    if (fields.dueDate !== baseline.dueDate) {
      patch.due_date = fields.dueDate || null;
    }
    if (fields.scheduledStart !== baseline.scheduledStart) {
      patch.scheduled_start = fromLocalInput(fields.scheduledStart);
    }
    if (fields.scheduledEnd !== baseline.scheduledEnd) {
      patch.scheduled_end = fromLocalInput(fields.scheduledEnd);
    }
    if (fields.estimatedMinutes !== baseline.estimatedMinutes) {
      patch.estimated_minutes = fields.estimatedMinutes;
    }
    if (fields.recurrenceRule.trim() !== baseline.recurrenceRule.trim()) {
      patch.recurrence_rule = fields.recurrenceRule.trim();
    }
    if (!sameNumberSet(blockedBy, baselineBlockedBy)) {
      patch.blocked_by = blockedBy;
    }
    if (scores.priority_score !== baselineScores.priority_score) {
      patch.priority_score = scores.priority_score;
    }
    if (scores.urgency_score !== baselineScores.urgency_score) {
      patch.urgency_score = scores.urgency_score;
    }
    if (scores.energy_required !== baselineScores.energy_required) {
      patch.energy_required = scores.energy_required;
    }
    if (scores.context_tag !== baselineScores.context_tag) {
      patch.context_tag = scores.context_tag;
    }
    return Object.keys(patch).length > 0 ? patch : null;
  };

  const refreshAfterConflict = async () => {
    try {
      const fresh = await getAPIClient().getTask(current.id);
      applyFresh(fresh);
      setConflict(t("tasks.conflict"));
      onSaved?.();
    } catch (refreshErr) {
      const reason = refreshErr instanceof Error ? refreshErr.message : String(refreshErr);
      setConflict(t("tasks.conflict_refresh_failed", { error: reason }));
    }
  };

  const save = async () => {
    if (!fields.title.trim() || blankExisting) return;
    setSaving(true);
    setError(null);
    setConflict(null);
    try {
      const api = getAPIClient();
      const version = current.version;

      // 1) 删除被移除的子任务
      for (const sub of deletedSubtasks) {
        await api.deleteSubtask(current.id, sub.id!, sub.version ?? 0);
      }

      // 2) 修改已有子任务（子任务自己的 version）
      for (const row of changedSubtasks) {
        const base = baseById.get(row.id!)!;
        const patch: { title?: string; estimated_minutes?: number } = {};
        if (row.title.trim() !== base.title) patch.title = row.title.trim();
        if (row.minutes !== base.minutes) patch.estimated_minutes = row.minutes;
        await api.updateSubtask(current.id, row.id!, patch, row.version ?? 0);
        row.version = (row.version ?? 0) + 1;
      }

      // 3) 新增子任务（父任务 version 只用于通过版本闸门）
      const existingCount = subtasks.filter((row) => row.id !== undefined).length;
      for (let i = 0; i < createdSubtasks.length; i++) {
        const row = createdSubtasks[i];
        const created = await api.createSubtask(
          current.id,
          {
            title: row.title.trim(),
            estimated_minutes: row.minutes,
            order_index: existingCount + i,
          },
          version,
        );
        row.id = created.id;
        row.version = created.version;
      }

      // 4) 父任务字段（只提交改动项 + 父任务 version）
      const patch = buildPatch();
      if (patch) {
        const updated = await api.updateTask(current.id, { version, ...patch });
        setCurrent(updated);
      }

      onSaved?.();
      onClose();
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      if (err instanceof VersionConflictError || msg.includes("HTTP 409")) {
        await refreshAfterConflict();
      } else {
        setError(msg);
      }
    } finally {
      setSaving(false);
    }
  };

  const labelClass = "block space-y-1.5";
  const labelTextClass = "text-sm font-medium text-[var(--my-on-surface)]";

  const projectOptions = projects.filter(
    (p) => !p.archived_at || p.id === fields.projectId,
  );

  return (
    <Modal
      title={t("tasks.edit_title")}
      onClose={onClose}
      testId="task-edit-modal"
      widthClass="max-w-xl"
      footer={
        <>
          <button
            type="button"
            className="btn btn-ghost"
            data-testid="task-edit-cancel"
            disabled={saving}
            onClick={onClose}
          >
            {t("button.cancel")}
          </button>
          <button
            type="button"
            className="btn btn-primary"
            data-testid="task-edit-save"
            disabled={saving || !fields.title.trim() || blankExisting}
            onClick={() => void save()}
          >
            {saving ? t("button.saving") : t("button.save")}
          </button>
        </>
      }
    >
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <section className="space-y-3">
          <h3 className="m-0 text-base font-semibold text-[var(--my-on-surface)]">
            {t("tasks.section_basic")}
          </h3>

          <label className={labelClass}>
            <span className={labelTextClass}>{t("tasks.field_title")}</span>
            <input
              className="my-input w-full"
              data-testid="task-edit-title"
              value={fields.title}
              onInput={(e) =>
                setField("title", (e.currentTarget as HTMLInputElement).value)
              }
            />
          </label>

          <label className={labelClass}>
            <span className={labelTextClass}>{t("tasks.field_notes")}</span>
            <textarea
              className="my-input min-h-[76px] w-full resize-y"
              rows={3}
              data-testid="task-edit-notes"
              value={fields.notes}
              onInput={(e) =>
                setField("notes", (e.currentTarget as HTMLTextAreaElement).value)
              }
            />
          </label>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className={labelClass}>
              <span className={labelTextClass}>{t("tasks.field_project")}</span>
              <select
                className="my-select w-full"
                data-testid="task-edit-project"
                value={fields.projectId !== null ? String(fields.projectId) : ""}
                onChange={(e) => {
                  const raw = (e.currentTarget as HTMLSelectElement).value;
                  setField("projectId", raw ? Number(raw) : null);
                }}
              >
                <option value="">{t("tasks.field_project_none")}</option>
                {projectOptions.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </label>

            <label className={labelClass}>
              <span className={labelTextClass}>{t("tasks.field_due_date")}</span>
              <input
                type="date"
                className="my-input w-full"
                data-testid="task-edit-due-date"
                value={fields.dueDate}
                onInput={(e) =>
                  setField("dueDate", (e.currentTarget as HTMLInputElement).value)
                }
              />
            </label>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className={labelClass}>
              <span className={labelTextClass}>
                {t("tasks.field_scheduled_start")}
              </span>
              <input
                type="datetime-local"
                className="my-input w-full"
                data-testid="task-edit-scheduled-start"
                value={fields.scheduledStart}
                onInput={(e) =>
                  setField(
                    "scheduledStart",
                    (e.currentTarget as HTMLInputElement).value,
                  )
                }
              />
            </label>
            <label className={labelClass}>
              <span className={labelTextClass}>
                {t("tasks.field_scheduled_end")}
              </span>
              <input
                type="datetime-local"
                className="my-input w-full"
                data-testid="task-edit-scheduled-end"
                value={fields.scheduledEnd}
                onInput={(e) =>
                  setField(
                    "scheduledEnd",
                    (e.currentTarget as HTMLInputElement).value,
                  )
                }
              />
            </label>
          </div>

          <label className={labelClass}>
            <span className={labelTextClass}>
              {t("tasks.field_estimated_minutes")}
            </span>
            <input
              type="number"
              min={0}
              step={5}
              className="my-input w-full"
              data-testid="task-edit-estimated-minutes"
              value={fields.estimatedMinutes}
              onInput={(e) =>
                setField(
                  "estimatedMinutes",
                  Math.max(
                    0,
                    Number((e.currentTarget as HTMLInputElement).value) || 0,
                  ),
                )
              }
            />
          </label>

          <div className="space-y-1.5">
            <span className={labelTextClass}>{t("tasks.field_tags")}</span>
            <input
              className="my-input w-full"
              data-testid="task-edit-tags"
              placeholder={t("tasks.field_tags_placeholder")}
              value={tagInput}
              onInput={(e) =>
                setTagInput((e.currentTarget as HTMLInputElement).value)
              }
            />
            <div className="flex flex-wrap gap-2">
              {selectedTags.map((name) => (
                <button
                  key={`selected-${name}`}
                  type="button"
                  className="my-filter-btn my-filter-btn-active px-2 py-1 text-xs"
                  data-testid={`task-tag-selected-${name}`}
                  onClick={() => toggleTag(name)}
                >
                  {name} ×
                </button>
              ))}
              {effectiveTags
                .filter((name) => !selectedTags.includes(name))
                .map((name) => (
                  <span
                    key={`pending-${name}`}
                    className="my-filter-btn px-2 py-1 text-xs"
                    data-testid={`task-tag-pending-${name}`}
                  >
                    {name}
                  </span>
                ))}
              {tags
                .filter((tg) => !selectedTags.includes(tg.name))
                .map((tg) => (
                  <button
                    key={`option-${tg.id}`}
                    type="button"
                    className="my-filter-btn px-2 py-1 text-xs"
                    data-testid={`task-tag-option-${tg.name}`}
                    onClick={() => toggleTag(tg.name)}
                  >
                    + {tg.name}
                  </button>
                ))}
            </div>
          </div>
        </section>

        <section className="space-y-3">
          <h3 className="m-0 text-base font-semibold text-[var(--my-on-surface)]">
            {t("tasks.section_subtasks")}
          </h3>

          {subtasks.length === 0 && (
            <p
              className="m-0 text-sm text-[var(--my-on-surface-variant)]"
              data-testid="subtasks-empty"
            >
              {t("tasks.subtasks_empty")}
            </p>
          )}

          <ul className="m-0 list-none space-y-2 p-0">
            {subtasks.map((row, index) => {
              const newIndex = subtasks
                .slice(0, index)
                .filter((s) => s.id === undefined).length;
              const key = row.id !== undefined ? String(row.id) : `new-${newIndex}`;
              return (
                <li key={key} className="flex items-center gap-2">
                  <input
                    className="my-input w-full flex-1"
                    aria-label={t("tasks.subtask_title")}
                    data-testid={`subtask-title-${key}`}
                    value={row.title}
                    onInput={(e) => {
                      const value = (e.currentTarget as HTMLInputElement).value;
                      setSubtasks((cur) =>
                        cur.map((s) => (s === row ? { ...s, title: value } : s)),
                      );
                    }}
                  />
                  <input
                    type="number"
                    min={0}
                    step={5}
                    className="my-input w-20"
                    aria-label={t("tasks.subtask_minutes")}
                    data-testid={`subtask-minutes-${key}`}
                    value={row.minutes}
                    onInput={(e) => {
                      const value = Math.max(
                        0,
                        Number((e.currentTarget as HTMLInputElement).value) || 0,
                      );
                      setSubtasks((cur) =>
                        cur.map((s) => (s === row ? { ...s, minutes: value } : s)),
                      );
                    }}
                  />
                  <button
                    type="button"
                    className="inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-xl text-[var(--my-on-surface-variant)] hover:text-error"
                    aria-label={t("tasks.subtask_delete")}
                    data-testid={`subtask-delete-${key}`}
                    onClick={() => {
                      setSubtasks((cur) => cur.filter((s) => s !== row));
                    }}
                  >
                    <CloseIcon />
                  </button>
                </li>
              );
            })}
          </ul>

          <button
            type="button"
            className="btn btn-sm btn-ghost"
            data-testid="subtask-add"
            onClick={() => {
              setSubtasks((cur) => [...cur, { title: "", minutes: 15 }]);
            }}
          >
            + {t("tasks.subtask_add")}
          </button>

          {blankExisting && (
            <p className="m-0 text-sm text-error" data-testid="subtask-invalid" role="alert">
              {t("tasks.subtask_invalid")}
            </p>
          )}
        </section>

        <section className="space-y-3">
          <h3 className="m-0 text-base font-semibold text-[var(--my-on-surface)]">
            {t("tasks.section_dependencies")}
          </h3>
          <div className="space-y-1.5">
            <span className={labelTextClass}>{t("tasks.field_blocked_by")}</span>
            {candidateRows.length === 0 ? (
              <p className="m-0 text-sm text-[var(--my-on-surface-variant)]">
                {t("tasks.field_blocked_by_empty")}
              </p>
            ) : (
              <ul
                className="m-0 max-h-40 list-none space-y-1 overflow-y-auto rounded-xl border border-[color-mix(in_oklab,var(--my-outline)_35%,transparent)] p-2"
                data-testid="task-edit-blocked-by"
              >
                {candidateRows.map((row) => (
                  <li key={row.id}>
                    <label className="flex items-center gap-2 text-sm text-[var(--my-on-surface)]">
                      <input
                        type="checkbox"
                        className="checkbox checkbox-sm"
                        data-testid={`blocked-by-${row.id}`}
                        checked={blockedBy.includes(row.id)}
                        onChange={(e) => {
                          const checked = (e.currentTarget as HTMLInputElement)
                            .checked;
                          setBlockedBy((cur) =>
                            checked
                              ? Array.from(new Set([...cur, row.id]))
                              : cur.filter((id) => id !== row.id),
                          );
                        }}
                      />
                      <span>{row.title}</span>
                    </label>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </section>

        <section className="space-y-3">
          <h3 className="m-0 text-base font-semibold text-[var(--my-on-surface)]">
            {t("tasks.section_recurrence")}
          </h3>
          <RecurrenceEditor
            value={fields.recurrenceRule}
            onChange={(rule) => setField("recurrenceRule", rule)}
          />
        </section>

        <section className="space-y-3">
          <h3 className="m-0 text-base font-semibold text-[var(--my-on-surface)]">
            {t("tasks.section_scores")}
          </h3>
          <ScoreFields value={scores} onChange={setScores} testId="score-edit-panel" />
        </section>

        {conflict && (
          <div className="alert alert-warning" data-testid="conflict-banner" role="alert">
            <span>{conflict}</span>
          </div>
        )}
        {error && (
          <div className="alert alert-error" data-testid="task-edit-error" role="alert">
            <span>{error}</span>
          </div>
        )}
      </form>
    </Modal>
  );
}
