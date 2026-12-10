import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, fireEvent, waitFor } from "@testing-library/preact";
import { WallpaperModal } from "../../components/WallpaperModal";

vi.mock("../../utils/i18n", () => ({
  t: (key: string) => {
    const translations: Record<string, string> = {
      "modal.select_wallpaper": "Select Wallpaper",
      "modal.solid": "Solid",
      "modal.image": "Image",
      "modal.color_picker": "Color Picker",
      "modal.current_wallpaper": "Current Wallpaper",
      "modal.image_url": "Image URL",
      "modal.enter_url": "Enter URL",
      "modal.add": "Add",
      "modal.upload_progress": "Uploading...",
      "modal.upload_image": "Upload",
      "modal.upload_fail": "Fetch failed",
      "modal.local_images": "Local Images",
      "modal.no_images": "No images",
    };
    return translations[key] || key;
  },
}));

const mockFetchWallpaperByUrl = vi.fn();
const mockListWallpapers = vi.fn();

vi.mock("../../utils/apiClientSingleton", () => ({
  getAPIClient: () => ({
    fetchWallpaperByUrl: mockFetchWallpaperByUrl,
    listWallpapers: mockListWallpapers,
    uploadWallpaper: vi.fn(),
  }),
}));

describe("WallpaperModal", () => {
  const mockOnChange = vi.fn();
  const mockOnClose = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
    mockListWallpapers.mockResolvedValue([]);
  });

  it("fetches wallpaper by URL on Add click and calls onChange with local: prefix, never raw URL", async () => {
    mockFetchWallpaperByUrl.mockResolvedValue({ filename: "123_test.png" });

    render(
      <WallpaperModal
        isOpen={true}
        value=""
        onChange={mockOnChange}
        onClose={mockOnClose}
      />
    );

    fireEvent.click(screen.getByText("Image"));

    const input = screen.getByPlaceholderText("Enter URL") as HTMLInputElement;
    fireEvent.input(input, { target: { value: "https://example.com/bg.jpg" } });

    const addButton = screen.getByText("Add");
    fireEvent.click(addButton);

    await waitFor(() => {
      expect(mockFetchWallpaperByUrl).toHaveBeenCalledWith("https://example.com/bg.jpg");
    });

    expect(mockOnChange).toHaveBeenCalledWith("local:123_test.png");
    expect(mockOnChange).not.toHaveBeenCalledWith("https://example.com/bg.jpg");
  });

  it("shows error and does NOT call onChange with raw URL when fetchWallpaperByUrl fails", async () => {
    mockFetchWallpaperByUrl.mockRejectedValue(new Error("Network error"));

    render(
      <WallpaperModal
        isOpen={true}
        value=""
        onChange={mockOnChange}
        onClose={mockOnClose}
      />
    );

    fireEvent.click(screen.getByText("Image"));

    const input = screen.getByPlaceholderText("Enter URL") as HTMLInputElement;
    fireEvent.input(input, { target: { value: "https://bad.example.com/bg.jpg" } });

    fireEvent.click(screen.getByText("Add"));

    await waitFor(() => {
      expect(screen.getByText("Fetch failed")).toBeTruthy();
    });

    expect(mockOnChange).not.toHaveBeenCalledWith("https://bad.example.com/bg.jpg");
    expect(mockOnChange).not.toHaveBeenCalled();
  });

  it("does NOT call onChange when just typing in the URL input", () => {
    render(
      <WallpaperModal
        isOpen={true}
        value=""
        onChange={mockOnChange}
        onClose={mockOnClose}
      />
    );

    fireEvent.click(screen.getByText("Image"));

    const input = screen.getByPlaceholderText("Enter URL") as HTMLInputElement;
    fireEvent.input(input, { target: { value: "https://example.com/test.jpg" } });

    expect(mockOnChange).not.toHaveBeenCalled();
  });

  it("预览图片加载失败时显示渐变兜底占位", async () => {
    render(
      <WallpaperModal
        isOpen={true}
        value="https://example.com/missing.jpg"
        onChange={mockOnChange}
        onClose={mockOnClose}
      />
    );

    const preview = await screen.findByTestId("modal-preview-img");
    expect(preview).toBeTruthy();

    fireEvent.error(preview);

    expect(screen.getByTestId("modal-preview-fallback")).toBeTruthy();
    expect(screen.queryByTestId("modal-preview-img")).toBeNull();
  });

  it("本地壁纸格子使用服务端缩略图并懒加载", async () => {
    mockListWallpapers.mockResolvedValue([{ name: "a.png" }]);

    const { container } = render(
      <WallpaperModal
        isOpen={true}
        value=""
        onChange={mockOnChange}
        onClose={mockOnClose}
      />
    );

    fireEvent.click(screen.getByText("Image"));

    const img = await waitFor(() => {
      const el = container.querySelector('img[src="/api/wallpapers/a.png/thumb?size=256"]') as HTMLImageElement;
      expect(el).toBeTruthy();
      return el;
    });
    expect(img.getAttribute("loading")).toBe("lazy");
    expect(img.getAttribute("decoding")).toBe("async");
  });
});