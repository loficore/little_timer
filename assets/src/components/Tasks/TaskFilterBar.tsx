/**
 * TaskFilterBar —— 待办页共享筛选栏：状态 / 项目 / 标签 / 关键词 / 截止日期范围。
 *
 * 纯受控：所有字段都来自 `filter`，变更时把合并后的完整筛选对象交给 `onChange`。
 * 缺省字段置为 undefined（apiClient 不会把它序列化到 query）。
 */

import { t } from "../../utils/i18n";
import type { ProjectDTO, TagDTO, TaskListFilter } from "../../types/tasks";

export interface TaskFilterBarProps {
  filter: TaskListFilter;
  projects: ProjectDTO[];
  tags: TagDTO[];
  onChange: (next: TaskListFilter) => void;
}

const STATUS_OPTIONS = [
  { value: "", labelKey: "tasks.status_all" },
  { value: "inbox", labelKey: "tasks.status_inbox" },
  { value: "active", labelKey: "tasks.status_active" },
  { value: "done", labelKey: "tasks.status_done" },
  { value: "archived", labelKey: "tasks.status_archived" },
] as const;

/** 待办共享筛选栏（状态 / 项目 / 标签 / 关键词 / 截止日期范围）。 */
export function TaskFilterBar({
  filter,
  projects,
  tags,
  onChange,
}: TaskFilterBarProps) {
  const update = (patch: Partial<TaskListFilter>) =>
    onChange({ ...filter, ...patch });

  const labelClass =
    "block space-y-1 text-xs font-medium text-[var(--my-on-surface-variant)]";

  return (
    <section
      className="my-surface-card grid grid-cols-1 gap-3 rounded-xl p-3 sm:grid-cols-2 lg:grid-cols-3"
      aria-label={t("tasks.filter_label")}
      data-testid="task-filter-bar"
    >
      <label className={labelClass}>
        <span>{t("tasks.filter_status")}</span>
        <select
          className="my-select w-full"
          data-testid="task-filter-status"
          value={filter.status ?? ""}
          onChange={(e) =>
            update({
              status: (e.currentTarget as HTMLSelectElement).value || undefined,
            })
          }
        >
          {STATUS_OPTIONS.map((opt) => (
            <option key={opt.value} value={opt.value}>
              {t(opt.labelKey)}
            </option>
          ))}
        </select>
      </label>

      <label className={labelClass}>
        <span>{t("tasks.filter_project")}</span>
        <select
          className="my-select w-full"
          data-testid="task-filter-project"
          value={
            filter.project_id !== undefined ? String(filter.project_id) : ""
          }
          onChange={(e) => {
            const raw = (e.currentTarget as HTMLSelectElement).value;
            update({ project_id: raw ? Number(raw) : undefined });
          }}
        >
          <option value="">{t("tasks.project_all")}</option>
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.archived_at ? `${p.name} (${t("tasks.project_archived")})` : p.name}
            </option>
          ))}
        </select>
      </label>

      <label className={labelClass}>
        <span>{t("tasks.filter_tag")}</span>
        <select
          className="my-select w-full"
          data-testid="task-filter-tag"
          value={filter.tag ?? ""}
          onChange={(e) =>
            update({
              tag: (e.currentTarget as HTMLSelectElement).value || undefined,
            })
          }
        >
          <option value="">{t("tasks.tag_all")}</option>
          {tags.map((tg) => (
            <option key={tg.id} value={tg.name}>
              {tg.name}
            </option>
          ))}
        </select>
      </label>

      <label className={labelClass}>
        <span>{t("tasks.filter_q")}</span>
        <input
          type="search"
          className="my-input w-full"
          data-testid="task-filter-q"
          placeholder={t("tasks.filter_q_placeholder")}
          value={filter.q ?? ""}
          onInput={(e) =>
            update({
              q: (e.currentTarget as HTMLInputElement).value || undefined,
            })
          }
        />
      </label>

      <label className={labelClass}>
        <span>{t("tasks.filter_due_from")}</span>
        <input
          type="date"
          className="my-input w-full"
          data-testid="task-filter-due-from"
          value={filter.due_from ?? ""}
          onInput={(e) =>
            update({
              due_from: (e.currentTarget as HTMLInputElement).value || undefined,
            })
          }
        />
      </label>

      <label className={labelClass}>
        <span>{t("tasks.filter_due_to")}</span>
        <input
          type="date"
          className="my-input w-full"
          data-testid="task-filter-due-to"
          value={filter.due_to ?? ""}
          onInput={(e) =>
            update({
              due_to: (e.currentTarget as HTMLInputElement).value || undefined,
            })
          }
        />
      </label>
    </section>
  );
}
