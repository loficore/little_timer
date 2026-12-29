import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent } from "@testing-library/preact";

vi.mock("../../../utils/i18n", () => ({
  t: (key: string) => key,
}));

import { ProjectTagManager } from "../../../components/Tasks/ProjectTagManager";
import type { ProjectDTO, TagDTO } from "../../../types/tasks";

const projects: ProjectDTO[] = [
  {
    id: 1,
    name: "工作",
    color: "#6366f1",
    order_index: 0,
    version: 4,
    created_at: "2026-12-29T00:00:00Z",
    updated_at: "2026-12-29T00:00:00Z",
  },
];

const tags: TagDTO[] = [{ id: 3, name: "紧急", color: "#ef4444", version: 2 }];

function makeProps() {
  return {
    projects,
    tags,
    onCreateProject: vi.fn(),
    onUpdateProject: vi.fn(),
    onDeleteProject: vi.fn(),
    onCreateTag: vi.fn(),
    onDeleteTag: vi.fn(),
  };
}

describe("ProjectTagManager", () => {
  beforeEach(() => vi.clearAllMocks());

  it("创建项目时调用 onCreateProject", () => {
    const props = makeProps();
    render(<ProjectTagManager {...props} />);

    fireEvent.input(screen.getByTestId("project-create-name"), {
      target: { value: "学习" },
    });
    fireEvent.click(screen.getByTestId("project-create-submit"));

    expect(props.onCreateProject).toHaveBeenCalledWith(
      expect.objectContaining({ name: "学习" }),
    );
  });

  it("删除标签需确认，确认后传入标签的 version", () => {
    const props = makeProps();
    render(<ProjectTagManager {...props} />);

    fireEvent.click(screen.getByTestId("tag-delete-3"));
    expect(props.onDeleteTag).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("delete-confirm-cancel"));
    expect(props.onDeleteTag).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId("tag-delete-3"));
    fireEvent.click(screen.getByTestId("delete-confirm-ok"));
    expect(props.onDeleteTag).toHaveBeenCalledWith(3, 2);
  });

  it("项目支持改名、归档与删除", () => {
    const props = makeProps();
    render(<ProjectTagManager {...props} />);

    fireEvent.click(screen.getByTestId("project-rename-1"));
    fireEvent.input(screen.getByTestId("project-rename-input-1"), {
      target: { value: "工作二" },
    });
    fireEvent.click(screen.getByTestId("project-save-1"));
    expect(props.onUpdateProject).toHaveBeenCalledWith(1, { name: "工作二" }, 4);

    fireEvent.click(screen.getByTestId("project-archive-1"));
    expect(props.onUpdateProject).toHaveBeenCalledWith(
      1,
      { archived: true },
      4,
    );

    fireEvent.click(screen.getByTestId("project-delete-1"));
    expect(props.onDeleteProject).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("delete-confirm-ok"));
    expect(props.onDeleteProject).toHaveBeenCalledWith(1, 4);
  });

  it("创建标签时调用 onCreateTag", () => {
    const props = makeProps();
    render(<ProjectTagManager {...props} />);

    fireEvent.input(screen.getByTestId("tag-create-name"), {
      target: { value: "阅读" },
    });
    fireEvent.click(screen.getByTestId("tag-create-submit"));

    expect(props.onCreateTag).toHaveBeenCalledWith(
      expect.objectContaining({ name: "阅读" }),
    );
  });
});
