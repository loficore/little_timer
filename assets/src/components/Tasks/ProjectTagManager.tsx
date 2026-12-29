/**
 * ProjectTagManager —— 项目与标签管理面板。
 *
 * - 项目：创建 / 改名 / 归档（取消归档）/ 删除；
 * - 标签：创建 / 删除（删除时带上标签自己的 version）。
 *
 * 纯展示 + 回调：数据与写操作由上层（useTasks）提供，409 处理与刷新集中在 hook。
 */

import { useState } from "preact/hooks";
import { t } from "../../utils/i18n";
import { Modal } from "../common/Modal";
import type { ProjectDTO, TagDTO } from "../../types/tasks";

type PendingDelete =
  | { kind: "project"; id: number; version: number }
  | { kind: "tag"; id: number; version: number };

export interface ProjectUpdatePatch {
  name?: string;
  color?: string;
  order_index?: number;
  archived?: boolean;
}

export interface ProjectTagManagerProps {
  projects: ProjectDTO[];
  tags: TagDTO[];
  onCreateProject: (input: { name: string; color?: string }) => void | Promise<unknown>;
  onUpdateProject: (
    id: number,
    patch: ProjectUpdatePatch,
    version: number,
  ) => void | Promise<unknown>;
  onDeleteProject: (id: number, version: number) => void | Promise<unknown>;
  onCreateTag: (input: { name: string; color?: string }) => void | Promise<unknown>;
  onDeleteTag: (id: number, version: number) => void | Promise<unknown>;
}

const DEFAULT_COLOR = "#6366f1";

/** 项目与标签管理面板：项目增改/归档/删除，标签创建/删除。 */
export function ProjectTagManager({
  projects,
  tags,
  onCreateProject,
  onUpdateProject,
  onDeleteProject,
  onCreateTag,
  onDeleteTag,
}: ProjectTagManagerProps) {
  const [projectName, setProjectName] = useState("");
  const [projectColor, setProjectColor] = useState(DEFAULT_COLOR);
  const [tagName, setTagName] = useState("");
  const [tagColor, setTagColor] = useState(DEFAULT_COLOR);
  const [editingId, setEditingId] = useState<number | null>(null);
  const [editingName, setEditingName] = useState("");
  const [pendingDelete, setPendingDelete] = useState<PendingDelete | null>(null);

  const confirmDelete = () => {
    if (!pendingDelete) return;
    const target = pendingDelete;
    setPendingDelete(null);
    if (target.kind === "project") {
      void onDeleteProject(target.id, target.version);
    } else {
      void onDeleteTag(target.id, target.version);
    }
  };

  const submitProject = () => {
    const name = projectName.trim();
    if (!name) return;
    void onCreateProject({ name, color: projectColor });
    setProjectName("");
  };

  const submitTag = () => {
    const name = tagName.trim();
    if (!name) return;
    void onCreateTag({ name, color: tagColor });
    setTagName("");
  };

  const saveRename = (project: ProjectDTO) => {
    const name = editingName.trim();
    if (name && name !== project.name) {
      void onUpdateProject(project.id, { name }, project.version);
    }
    setEditingId(null);
    setEditingName("");
  };

  const sectionTitleClass =
    "m-0 text-base font-semibold text-[var(--my-on-surface)]";
  const inputClass = "my-input w-full";
  const labelClass = "block space-y-1 text-xs font-medium text-[var(--my-on-surface-variant)]";

  return (
    <div className="space-y-6" data-testid="project-tag-manager">
      <section className="space-y-3" aria-label={t("tasks.projects")}>
        <h3 className={sectionTitleClass}>{t("tasks.projects")}</h3>

        <form
          className="space-y-2"
          onSubmit={(e) => {
            e.preventDefault();
            submitProject();
          }}
        >
          <label className={labelClass}>
            <span>{t("tasks.project_name")}</span>
            <input
              className={inputClass}
              data-testid="project-create-name"
              placeholder={t("tasks.project_create_placeholder")}
              value={projectName}
              onInput={(e) =>
                setProjectName((e.currentTarget as HTMLInputElement).value)
              }
            />
          </label>
          <div className="flex items-center gap-2">
            <label className="flex items-center gap-2 text-xs text-[var(--my-on-surface-variant)]">
              <span>{t("tasks.color")}</span>
              <input
                type="color"
                className="h-8 w-10 cursor-pointer rounded border-0 bg-transparent p-0"
                data-testid="project-create-color"
                value={projectColor}
                onInput={(e) =>
                  setProjectColor((e.currentTarget as HTMLInputElement).value)
                }
              />
            </label>
            <button
              type="submit"
              className="btn btn-primary btn-sm ml-auto"
              data-testid="project-create-submit"
              disabled={!projectName.trim()}
            >
              {t("tasks.project_create")}
            </button>
          </div>
        </form>

        <ul className="m-0 list-none space-y-2 p-0">
          {projects.map((project) => {
            const archived = !!project.archived_at;
            const editing = editingId === project.id;
            return (
              <li
                key={project.id}
                className="my-surface-card flex flex-col gap-2 rounded-xl p-3"
                data-testid={`project-item-${project.id}`}
              >
                <div className="flex items-center gap-2">
                  <span
                    className="h-3 w-3 shrink-0 rounded-full"
                    style={{ backgroundColor: project.color }}
                  />
                  {editing ? (
                    <input
                      className="my-input flex-1"
                      data-testid={`project-rename-input-${project.id}`}
                      value={editingName}
                      aria-label={t("tasks.project_name")}
                      onInput={(e) =>
                        setEditingName(
                          (e.currentTarget as HTMLInputElement).value,
                        )
                      }
                    />
                  ) : (
                    <span className="min-w-0 flex-1 break-words text-sm font-medium text-[var(--my-on-surface)]">
                      {project.name}
                    </span>
                  )}
                  {archived && (
                    <span className="rounded-full bg-[color-mix(in_oklab,var(--my-outline)_20%,transparent)] px-2 py-0.5 text-xs text-[var(--my-on-surface-variant)]">
                      {t("tasks.project_archived")}
                    </span>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-2">
                  {editing ? (
                    <>
                      <button
                        type="button"
                        className="btn btn-primary btn-xs"
                        data-testid={`project-save-${project.id}`}
                        onClick={() => saveRename(project)}
                      >
                        {t("button.save")}
                      </button>
                      <button
                        type="button"
                        className="btn btn-ghost btn-xs"
                        onClick={() => {
                          setEditingId(null);
                          setEditingName("");
                        }}
                      >
                        {t("button.cancel")}
                      </button>
                    </>
                  ) : (
                    <>
                      <button
                        type="button"
                        className="btn btn-ghost btn-xs"
                        data-testid={`project-rename-${project.id}`}
                        onClick={() => {
                          setEditingId(project.id);
                          setEditingName(project.name);
                        }}
                      >
                        {t("tasks.project_rename")}
                      </button>
                      <button
                        type="button"
                        className="btn btn-ghost btn-xs"
                        data-testid={`project-archive-${project.id}`}
                        onClick={() =>
                          void onUpdateProject(
                            project.id,
                            { archived: !archived },
                            project.version,
                          )
                        }
                      >
                        {archived
                          ? t("tasks.project_unarchive")
                          : t("tasks.project_archive")}
                      </button>
                      <button
                        type="button"
                        className="btn btn-ghost btn-xs text-error"
                        data-testid={`project-delete-${project.id}`}
                        onClick={() =>
                          setPendingDelete({
                            kind: "project",
                            id: project.id,
                            version: project.version,
                          })
                        }
                      >
                        {t("tasks.project_delete")}
                      </button>
                    </>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      </section>

      <section className="space-y-3" aria-label={t("tasks.tags")}>
        <h3 className={sectionTitleClass}>{t("tasks.tags")}</h3>

        <form
          className="space-y-2"
          onSubmit={(e) => {
            e.preventDefault();
            submitTag();
          }}
        >
          <label className={labelClass}>
            <span>{t("tasks.tag_name")}</span>
            <input
              className={inputClass}
              data-testid="tag-create-name"
              placeholder={t("tasks.tag_create_placeholder")}
              value={tagName}
              onInput={(e) =>
                setTagName((e.currentTarget as HTMLInputElement).value)
              }
            />
          </label>
          <div className="flex items-center gap-2">
            <label className="flex items-center gap-2 text-xs text-[var(--my-on-surface-variant)]">
              <span>{t("tasks.color")}</span>
              <input
                type="color"
                className="h-8 w-10 cursor-pointer rounded border-0 bg-transparent p-0"
                data-testid="tag-create-color"
                value={tagColor}
                onInput={(e) =>
                  setTagColor((e.currentTarget as HTMLInputElement).value)
                }
              />
            </label>
            <button
              type="submit"
              className="btn btn-primary btn-sm ml-auto"
              data-testid="tag-create-submit"
              disabled={!tagName.trim()}
            >
              {t("tasks.tag_create")}
            </button>
          </div>
        </form>

        <ul className="m-0 list-none space-y-2 p-0">
          {tags.map((tag) => (
            <li
              key={tag.id}
              className="my-surface-card flex items-center gap-2 rounded-xl p-3"
              data-testid={`tag-item-${tag.id}`}
            >
              <span
                className="h-3 w-3 shrink-0 rounded-full"
                style={{ backgroundColor: tag.color }}
              />
              <span className="min-w-0 flex-1 break-words text-sm font-medium text-[var(--my-on-surface)]">
                {tag.name}
              </span>
              <button
                type="button"
                className="btn btn-ghost btn-xs text-error"
                data-testid={`tag-delete-${tag.id}`}
                onClick={() =>
                  setPendingDelete({
                    kind: "tag",
                    id: tag.id,
                    version: tag.version,
                  })
                }
              >
                {t("tasks.tag_delete")}
              </button>
            </li>
          ))}
        </ul>
      </section>

      {pendingDelete && (
        <Modal
          title={
            pendingDelete.kind === "project"
              ? t("tasks.delete_project_confirm")
              : t("tasks.delete_tag_confirm")
          }
          onClose={() => setPendingDelete(null)}
          testId="delete-confirm-modal"
          footer={
            <>
              <button
                type="button"
                className="btn btn-ghost"
                data-testid="delete-confirm-cancel"
                onClick={() => setPendingDelete(null)}
              >
                {t("button.cancel")}
              </button>
              <button
                type="button"
                className="btn btn-error"
                data-testid="delete-confirm-ok"
                onClick={confirmDelete}
              >
                {t("button.delete")}
              </button>
            </>
          }
        >
          <p className="m-0 text-sm text-[var(--my-on-surface-variant)]">
            {pendingDelete.kind === "project"
              ? t("tasks.delete_project_confirm_desc")
              : t("tasks.delete_tag_confirm_desc")}
          </p>
        </Modal>
      )}
    </div>
  );
}
