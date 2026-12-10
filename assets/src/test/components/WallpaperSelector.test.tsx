import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/preact";
import { WallpaperSelector } from "../../components/WallpaperSelector";

vi.mock("../../utils/i18n", () => ({
  t: (key: string) => {
    const translations: Record<string, string> = {
      "modal.wallpaper": "Wallpaper",
      "modal.gradient": "Gradient",
      "modal.solid": "Solid",
      "modal.image": "Image",
      "modal.none": "None",
      "modal.preview": "Preview",
      "modal.image_url_placeholder": "Enter image URL",
      "modal.gradient_": "None",
      "modal.gradient_sunset": "Sunset",
      "modal.gradient_ocean": "Ocean",
      "modal.gradient_night": "Night",
      "modal.gradient_forest": "Forest",
      "modal.gradient_dawn": "Dawn",
      "modal.gradient_aurora": "Aurora",
      "modal.gradient_coral": "Coral",
      "modal.gradient_mint": "Mint",
      "modal.upload_fail": "Upload failed",
      "upload_fail": "Upload failed",
      "modal.add": "Add",
      "add": "Add",
      "upload_image": "Upload",
      "upload_progress": "Uploading...",
    };
    return translations[key] || key;
  },
}));

const mockFetchWallpaperByUrl = vi.fn();
const mockListWallpapers = vi.fn().mockResolvedValue([]);
const mockUploadWallpaper = vi.fn();

vi.mock("../../utils/apiClientSingleton", () => ({
  getAPIClient: () => ({
    fetchWallpaperByUrl: mockFetchWallpaperByUrl,
    listWallpapers: mockListWallpapers,
    uploadWallpaper: mockUploadWallpaper,
  }),
  APIClient: class {},
}));

describe("WallpaperSelector", () => {
  const mockOnChange = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
    mockListWallpapers.mockResolvedValue([]);
  });

  it("应该渲染壁纸选择器", () => {
    const { container } = render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    expect(container.querySelector(".form-control")).toBeTruthy();
  });

  it("应该显示标签", () => {
    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    expect(screen.getByText("Wallpaper")).toBeTruthy();
  });

  it("应该渲染三个 Tab", () => {
    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    expect(screen.getByText("Gradient")).toBeTruthy();
    expect(screen.getByText("Solid")).toBeTruthy();
    expect(screen.getByText("Image")).toBeTruthy();
  });

  it("默认应该显示渐变选择", () => {
    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    const gradientTab = screen.getByText("Gradient").closest("button");
    expect(gradientTab?.className).toContain("tab-active");
  });

  it("渐变值应该显示渐变选择面板", () => {
    render(
      <WallpaperSelector
        value="linear-gradient(135deg, #f97316 0%, #ec4899 50%, #8b5cf6 100%)"
        onChange={mockOnChange}
      />
    );

    const tabs = screen.getAllByRole("button");
    const gradientTab = screen.getByText("Gradient").closest("button");
    expect(gradientTab?.className).toContain("tab-active");
  });

  it("颜色值应该显示颜色选择面板", () => {
    render(
      <WallpaperSelector
        value="#121212"
        onChange={mockOnChange}
      />
    );

    const solidTab = screen.getByText("Solid").closest("button");
    expect(solidTab?.className).toContain("tab-active");
  });

  it("图片 URL 应该显示图片输入面板", () => {
    render(
      <WallpaperSelector
        value="https://example.com/image.jpg"
        onChange={mockOnChange}
      />
    );

    const imageTab = screen.getByText("Image").closest("button");
    expect(imageTab?.className).toContain("tab-active");
  });

  it("点击颜色 Tab 应该切换到颜色面板", () => {
    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    fireEvent.click(screen.getByText("Solid"));
    const solidTab = screen.getByText("Solid").closest("button");
    expect(solidTab?.className).toContain("tab-active");
  });

  it("点击图片 Tab 应该切换到图片面板", () => {
    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    fireEvent.click(screen.getByText("Image"));
    const imageTab = screen.getByText("Image").closest("button");
    expect(imageTab?.className).toContain("tab-active");

    expect(screen.getByPlaceholderText("Enter image URL")).toBeTruthy();
  });

  it("选择渐变时应该调用 onChange", () => {
    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    const buttons = screen.getAllByRole("button");
    const sunsetButton = buttons.find(b => b.title === "Sunset");
    if (sunsetButton) {
      fireEvent.click(sunsetButton);
      expect(mockOnChange).toHaveBeenCalled();
    }
  });

  it("选择颜色时应该调用 onChange", () => {
    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    fireEvent.click(screen.getByText("Solid"));

    const colorButtons = screen.getAllByRole("button");
    const firstColorButton = colorButtons.find(b => b.type === "button" && !b.className.includes("tab"));
    if (firstColorButton) {
      fireEvent.click(firstColorButton);
      expect(mockOnChange).toHaveBeenCalled();
    }
  });

  it("输入图片 URL 时不应该自动调用 onChange，点击 Add 按钮后才调用", async () => {
    mockFetchWallpaperByUrl.mockResolvedValue({ filename: "456_test.png" });

    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    fireEvent.click(screen.getByText("Image"));

    const input = screen.getByPlaceholderText("Enter image URL") as HTMLInputElement;
    fireEvent.input(input, { target: { value: "https://example.com/test.jpg" } });

    expect(mockOnChange).not.toHaveBeenCalled();

    const addButton = screen.getByText("Add");
    fireEvent.click(addButton);

    await waitFor(() => {
      expect(mockOnChange).toHaveBeenCalledWith("local:456_test.png");
    });
  });

  it("空图片 URL 不应该调用 onChange", () => {
    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    fireEvent.click(screen.getByText("Image"));

    const input = screen.getByPlaceholderText("Enter image URL") as HTMLInputElement;
    fireEvent.input(input, { target: { value: "   " } });

    expect(mockOnChange).not.toHaveBeenCalled();
  });

  it("fetchWallpaperByUrl 失败时显示错误，不调用 onChange", async () => {
    mockFetchWallpaperByUrl.mockRejectedValue(new Error("Network error"));

    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    fireEvent.click(screen.getByText("Image"));

    const input = screen.getByPlaceholderText("Enter image URL") as HTMLInputElement;
    fireEvent.input(input, { target: { value: "https://bad.com/image.jpg" } });

    const addButton = screen.getByText("Add");
    fireEvent.click(addButton);

    await waitFor(() => {
      expect(screen.getByText("Upload failed")).toBeTruthy();
    });

    expect(mockOnChange).not.toHaveBeenCalled();
  });

  it("仅输入 URL 不点击 Add 不应调用 onChange", () => {
    render(
      <WallpaperSelector
        value=""
        onChange={mockOnChange}
      />
    );

    fireEvent.click(screen.getByText("Image"));

    const input = screen.getByPlaceholderText("Enter image URL") as HTMLInputElement;
    fireEvent.input(input, { target: { value: "https://example.com/photo.jpg" } });

    expect(mockOnChange).not.toHaveBeenCalled();
  });

  it("预览图片加载失败时显示渐变兜底占位", () => {
    render(
      <WallpaperSelector
        value="https://example.com/missing.jpg"
        onChange={mockOnChange}
      />
    );

    const preview = screen.getByTestId("selector-preview-img") as HTMLImageElement;
    expect(preview).toBeTruthy();

    fireEvent.error(preview);

    expect(screen.getByTestId("selector-preview-fallback")).toBeTruthy();
    expect(screen.queryByTestId("selector-preview-img")).toBeNull();
  });

  it("本地壁纸的预览用原图、格子用服务端缩略图，格子带懒加载", async () => {
    mockListWallpapers.mockResolvedValue([{ name: "a.png" }]);

    const { container } = render(
      <WallpaperSelector
        value="local:a.png"
        onChange={mockOnChange}
      />
    );

    // 预览是通栏 h-20，缩略图（短边上限 512）覆盖不住它的宽度，
    // 所以预览保持原图；只有网格格子走缩略图。
    const preview = screen.getByTestId("selector-preview-img") as HTMLImageElement;
    expect(preview.getAttribute("src")).toBe("/api/wallpapers/a.png");

    const grid = await waitFor(() => {
      const img = container.querySelector('img[alt="a.png"]') as HTMLImageElement;
      expect(img).toBeTruthy();
      return img;
    });
    expect(grid.getAttribute("src")).toBe("/api/wallpapers/a.png/thumb?size=288");
    expect(grid.getAttribute("loading")).toBe("lazy");
    expect(grid.getAttribute("decoding")).toBe("async");
  });

  it("远程壁纸的预览仍然使用原图 URL", () => {
    render(
      <WallpaperSelector
        value="https://example.com/a.jpg"
        onChange={mockOnChange}
      />
    );

    const preview = screen.getByTestId("selector-preview-img") as HTMLImageElement;
    expect(preview.getAttribute("src")).toBe("https://example.com/a.jpg");
  });
});