import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/preact";

const mocks = vi.hoisted(() => ({
  client: {
    exportTasks: vi.fn(),
    importTasks: vi.fn(),
  },
}));

vi.mock("../../../utils/apiClientSingleton", () => ({
  getAPIClient: () => mocks.client,
}));

vi.mock("../../../utils/i18n", () => ({
  t: (key: string, params?: Record<string, unknown>) => {
    const translations: Record<string, string> = {
      "tasks.import_export": "导入/导出",
      "tasks.io_format": "格式",
      "tasks.io_format_markdown": "Markdown",
      "tasks.io_format_json": "JSON",
      "tasks.io_export": "导出",
      "tasks.io_exporting": "导出中…",
      "tasks.io_export_success": "已导出",
      "tasks.io_export_fail": "导出失败",
      "tasks.io_import_section": "导入",
      "tasks.io_import_hint": "粘贴或选择 Markdown / JSON 文件",
      "tasks.io_import_placeholder": "粘贴 Markdown 或 JSON 内容",
      "tasks.io_import_file": "选择文件",
      "tasks.io_import_submit": "开始导入",
      "tasks.io_importing": "导入中…",
      "tasks.io_import_result": "导入完成",
      "tasks.io_result_tasks": "新增任务",
      "tasks.io_result_subtasks": "新增子任务",
      "tasks.io_result_projects": "新增项目",
      "tasks.io_result_tags": "新增标签",
      "tasks.io_errors": "导入错误",
      "tasks.io_error_line": "第 {line} 行",
      "tasks.io_error_index": "第 {index} 项",
      "tasks.io_import_fail": "导入失败",
      "tasks.io_import_empty": "请输入要导入的内容",
      "button.close": "关闭",
      "common.close": "关闭",
    };
    let result = translations[key] || key;
    if (params) {
      Object.entries(params).forEach(([k, v]) => {
        result = result.replace(`{${k}}`, String(v));
      });
    }
    return result;
  },
}));

vi.mock("../../../components/common/Toast", () => ({
  showToast: vi.fn(),
}));

import { ImportExportDialog } from "../../../components/Tasks/ImportExportDialog";

describe("ImportExportDialog", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.client.exportTasks.mockResolvedValue("# Tasks\n- [ ] 写周报");
    mocks.client.importTasks.mockResolvedValue({
      created_tasks: 0,
      created_subtasks: 0,
      created_projects: 0,
      created_tags: 0,
      errors: [],
    });
  });

  it("默认 Markdown 导出调用 exportTasks(markdown)", async () => {
    render(<ImportExportDialog open onClose={vi.fn()} onImported={vi.fn()} />);

    fireEvent.click(screen.getByTestId("import-export-export"));

    await waitFor(() => {
      expect(mocks.client.exportTasks).toHaveBeenCalledWith("markdown");
    });
  });

  it("导入结果展示计数与错误行", async () => {
    mocks.client.importTasks.mockResolvedValue({
      created_tasks: 2,
      created_subtasks: 1,
      created_projects: 1,
      created_tags: 3,
      errors: [{ line: 3, message: "缺少标题" }],
    });
    const onImported = vi.fn();

    render(<ImportExportDialog open onClose={vi.fn()} onImported={onImported} />);

    fireEvent.input(screen.getByTestId("import-export-text"), {
      target: { value: "- [ ] 写周报\n- [ ] 买菜" },
    });
    fireEvent.click(screen.getByTestId("import-export-import"));

    await waitFor(() => {
      expect(mocks.client.importTasks).toHaveBeenCalledWith(
        "markdown",
        "- [ ] 写周报\n- [ ] 买菜",
      );
    });

    await waitFor(() => {
      expect(screen.getByTestId("import-result-created-tasks").textContent).toContain("2");
    });
    expect(screen.getByTestId("import-result-created-subtasks").textContent).toContain("1");
    expect(screen.getByTestId("import-result-created-projects").textContent).toContain("1");
    expect(screen.getByTestId("import-result-created-tags").textContent).toContain("3");
    expect(screen.getByTestId("import-result-errors").textContent).toContain("第 3 行");
    expect(screen.getByTestId("import-result-errors").textContent).toContain("缺少标题");
    expect(onImported).toHaveBeenCalled();
  });

  it("选择 JSON 格式后导出调用 exportTasks(json)", async () => {
    render(<ImportExportDialog open onClose={vi.fn()} onImported={vi.fn()} />);

    const select = screen.getByTestId("import-export-format") as HTMLSelectElement;
    select.value = "json";
    fireEvent(select, new Event("change", { bubbles: true }));

    fireEvent.click(screen.getByTestId("import-export-export"));

    await waitFor(() => {
      expect(mocks.client.exportTasks).toHaveBeenCalledWith("json");
    });
  });
});
