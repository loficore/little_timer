/**
 * ImportExportDialog —— 待办导入/导出弹窗。
 *
 * 复用共用 Modal 壳（visual-design-spec R7）与 Toast；导出走
 * `apiClient.exportTasks(format)` 并触发下载（无 Blob/URL 能力时退回复制），
 * 导入支持粘贴文本或读取文件，展示 `ImportResultDTO` 计数与逐行错误。
 */

import { useEffect, useState } from "preact/hooks";
import type { ImportResultDTO } from "../../types/tasks";
import { Modal } from "../common/Modal";
import { showToast } from "../common/Toast";
import { getAPIClient } from "../../utils/apiClientSingleton";
import { t } from "../../utils/i18n";

type ImportExportFormat = "markdown" | "json";

export interface ImportExportDialogProps {
  open: boolean;
  onClose: () => void;
  /** 导入成功后通知外层刷新任务/项目/标签。 */
  onImported: () => void | Promise<void>;
}

/** 优先触发浏览器下载；环境不支持 Blob/URL 时退回复制到剪贴板。 */
const triggerDownloadOrCopy = async (content: string, format: ImportExportFormat) => {
  if (
    typeof document !== "undefined" &&
    typeof URL !== "undefined" &&
    typeof URL.createObjectURL === "function"
  ) {
    const blob = new Blob([content], {
      type: format === "json" ? "application/json" : "text/markdown",
    });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = format === "json" ? "tasks.json" : "tasks.md";
    document.body.appendChild(anchor);
    anchor.click();
    document.body.removeChild(anchor);
    URL.revokeObjectURL(url);
    return;
  }

  if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(content);
  }
};

/** 待办导入/导出弹窗（Markdown / JSON）。 */
export function ImportExportDialog({
  open,
  onClose,
  onImported,
}: ImportExportDialogProps) {
  const [format, setFormat] = useState<ImportExportFormat>("markdown");
  const [importText, setImportText] = useState("");
  const [result, setResult] = useState<ImportResultDTO | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [exporting, setExporting] = useState(false);
  const [importing, setImporting] = useState(false);

  useEffect(() => {
    if (open) {
      setImportText("");
      setResult(null);
      setError(null);
    }
  }, [open]);

  if (!open) return null;

  const handleExport = async () => {
    setExporting(true);
    try {
      const content = await getAPIClient().exportTasks(format);
      await triggerDownloadOrCopy(content, format);
      showToast(t("tasks.io_export_success"), "success");
    } catch (err) {
      const message = err instanceof Error && err.message ? err.message : t("tasks.io_export_fail");
      showToast(message, "error");
    } finally {
      setExporting(false);
    }
  };

  const handleFileChange = async (e: Event) => {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    try {
      const text = typeof file.text === "function"
        ? await file.text()
        : await new Promise<string>((resolve, reject) => {
          const reader = new FileReader();
          reader.onload = () =>
            resolve(typeof reader.result === "string" ? reader.result : "");
          reader.onerror = () => reject(reader.error ?? new Error("read failed"));
          reader.readAsText(file);
        });
      setImportText(text);
      setError(null);
    } catch (err) {
      const message = err instanceof Error && err.message ? err.message : t("tasks.io_import_fail");
      setError(message);
    } finally {
      input.value = "";
    }
  };

  const handleImport = async () => {
    const text = importText.trim();
    if (!text) {
      setError(t("tasks.io_import_empty"));
      return;
    }
    setImporting(true);
    setError(null);
    setResult(null);
    try {
      const res = await getAPIClient().importTasks(format, text);
      setResult(res);
      showToast(t("tasks.io_import_result"), "success");
      await onImported();
    } catch (err) {
      const message = err instanceof Error && err.message ? err.message : t("tasks.io_import_fail");
      setError(message);
      showToast(message, "error");
    } finally {
      setImporting(false);
    }
  };

  const renderErrorLocation = (err: ImportResultDTO["errors"][number]) => {
    if (typeof err.line === "number") return t("tasks.io_error_line", { line: err.line });
    if (typeof err.index === "number") return t("tasks.io_error_index", { index: err.index });
    return "";
  };

  const resultItems: { testId: string; labelKey: string; value: number }[] = result
    ? [
      { testId: "import-result-created-tasks", labelKey: "tasks.io_result_tasks", value: result.created_tasks },
      { testId: "import-result-created-subtasks", labelKey: "tasks.io_result_subtasks", value: result.created_subtasks },
      { testId: "import-result-created-projects", labelKey: "tasks.io_result_projects", value: result.created_projects },
      { testId: "import-result-created-tags", labelKey: "tasks.io_result_tags", value: result.created_tags },
    ]
    : [];

  return (
    <Modal
      title={t("tasks.import_export")}
      onClose={onClose}
      testId="import-export-dialog"
      widthClass="max-w-2xl"
      footer={
        <button type="button" className="btn btn-ghost" onClick={onClose}>
          {t("button.close")}
        </button>
      }
    >
      <div className="space-y-5">
        <div className="flex flex-col gap-1">
          <label
            className="text-sm font-medium text-[var(--my-on-surface)]"
            htmlFor="import-export-format"
          >
            {t("tasks.io_format")}
          </label>
          <select
            id="import-export-format"
            data-testid="import-export-format"
            className="my-input w-full max-w-xs"
            value={format}
            onChange={(e) => {
              const next = (e.currentTarget as HTMLSelectElement).value;
              setFormat(next === "json" ? "json" : "markdown");
            }}
          >
            <option value="markdown">{t("tasks.io_format_markdown")}</option>
            <option value="json">{t("tasks.io_format_json")}</option>
          </select>
        </div>

        <section className="space-y-2">
          <button
            type="button"
            className="btn btn-primary"
            data-testid="import-export-export"
            disabled={exporting}
            onClick={() => void handleExport()}
          >
            {exporting ? t("tasks.io_exporting") : t("tasks.io_export")}
          </button>
        </section>

        <div className="h-px bg-[color:color-mix(in_oklab,var(--my-outline)_18%,transparent)]" />

        <section className="space-y-3">
          <h3 className="m-0 text-base font-semibold text-[var(--my-on-surface)]">
            {t("tasks.io_import_section")}
          </h3>
          <p className="m-0 text-sm text-[var(--my-on-surface-variant)]">
            {t("tasks.io_import_hint")}
          </p>
          <textarea
            className="my-input min-h-[8rem] w-full"
            data-testid="import-export-text"
            aria-label={t("tasks.io_import_placeholder")}
            placeholder={t("tasks.io_import_placeholder")}
            value={importText}
            onInput={(e) => setImportText((e.currentTarget as HTMLTextAreaElement).value)}
          />
          <div className="flex flex-wrap items-center gap-2">
            <label className="btn btn-ghost cursor-pointer">
              {t("tasks.io_import_file")}
              <input
                type="file"
                className="hidden"
                data-testid="import-export-file"
                accept=".md,.markdown,.json,text/markdown,application/json"
                onChange={(e) => void handleFileChange(e)}
              />
            </label>
            <button
              type="button"
              className="btn btn-primary"
              data-testid="import-export-import"
              disabled={importing || !importText.trim()}
              onClick={() => void handleImport()}
            >
              {importing ? t("tasks.io_importing") : t("tasks.io_import_submit")}
            </button>
          </div>
        </section>

        {error && (
          <div className="alert alert-error" role="alert" data-testid="import-export-error">
            <span>{error}</span>
          </div>
        )}

        {result && (
          <section className="space-y-3" data-testid="import-export-result">
            <h3 className="m-0 text-base font-semibold text-[var(--my-on-surface)]">
              {t("tasks.io_import_result")}
            </h3>
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              {resultItems.map((item) => (
                <div key={item.testId} className="my-surface-card rounded-xl px-3 py-2">
                  <p className="m-0 text-xs text-[var(--my-on-surface-variant)]">
                    {t(item.labelKey)}
                  </p>
                  <p
                    className="m-0 text-xl font-bold text-[var(--my-on-surface)]"
                    data-testid={item.testId}
                  >
                    {item.value}
                  </p>
                </div>
              ))}
            </div>
            {result.errors.length > 0 && (
              <div className="space-y-2" data-testid="import-result-errors">
                <h4 className="m-0 text-sm font-semibold text-[var(--my-on-surface)]">
                  {t("tasks.io_errors")}
                </h4>
                <ul className="m-0 list-disc space-y-1 pl-5 text-sm text-[var(--my-on-surface)]">
                  {result.errors.map((err, idx) => (
                    <li key={idx}>
                      <span className="font-medium">{renderErrorLocation(err)}</span>
                      {renderErrorLocation(err) ? " " : ""}
                      {err.message}
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </section>
        )}
      </div>
    </Modal>
  );
}
