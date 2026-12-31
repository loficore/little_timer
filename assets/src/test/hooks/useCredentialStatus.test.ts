import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/preact";
import { useCredentialStatus } from "../../hooks/useCredentialStatus";
import { VersionConflictError } from "../../utils/apiClient";

vi.mock("../../utils/apiClientSingleton", () => ({
  getAPIClient: vi.fn(),
}));

vi.mock("../../utils/i18n", () => ({
  t: vi.fn((key: string) => key),
}));

import { getAPIClient } from "../../utils/apiClientSingleton";

const mockClient = {
  getCredentialStatus: vi.fn(),
  unlockCredentials: vi.fn(),
};

describe("useCredentialStatus", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    (getAPIClient as ReturnType<typeof vi.fn>).mockReturnValue(mockClient);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("锁定态返回 status.locked === true", async () => {
    mockClient.getCredentialStatus.mockResolvedValue({
      backend: "secret-service",
      reason: "locked",
      detail: "",
      has_secret: true,
      locked: true,
    });

    const { result } = renderHook(() => useCredentialStatus());

    await waitFor(() => {
      expect(result.current.loading).toBe(false);
    });
    expect(result.current.status?.locked).toBe(true);
    expect(result.current.status?.reason).toBe("locked");
  });

  it("启动发现锁定时主动触发一次原生解锁对话框", async () => {
    mockClient.getCredentialStatus.mockResolvedValue({
      backend: "secret-service",
      reason: "locked",
      detail: "",
      has_secret: true,
      locked: true,
    });
    mockClient.unlockCredentials.mockResolvedValue({
      backend: "secret-service",
      reason: "",
      detail: "",
      has_secret: true,
      locked: false,
    });

    const { result } = renderHook(() => useCredentialStatus());

    await waitFor(() => {
      expect(result.current.status?.locked).toBe(false);
    });
    // 只自动弹一次，不会因为状态刷新反复触发。
    expect(mockClient.unlockCredentials).toHaveBeenCalledTimes(1);
    expect(result.current.error).toBeNull();
  });

  it("手动 unlock() 成功后用返回状态覆盖 status", async () => {
    mockClient.getCredentialStatus.mockResolvedValue({
      backend: "secret-service",
      reason: "locked",
      detail: "",
      has_secret: true,
      locked: true,
    });
    // 第一次（启动时自动弹出的对话框）被用户取消，之后手动点重试成功。
    mockClient.unlockCredentials
      .mockRejectedValueOnce(new VersionConflictError("version conflict", "unlock_failed"))
      .mockResolvedValueOnce({
        backend: "secret-service",
        reason: "",
        detail: "",
        has_secret: true,
        locked: false,
      });

    const { result } = renderHook(() => useCredentialStatus());
    await waitFor(() => {
      expect(result.current.error).toBe("credentials.unlock_failed");
    });

    let next: unknown;
    await act(async () => {
      next = await result.current.unlock();
    });

    expect(mockClient.unlockCredentials).toHaveBeenCalledTimes(2);
    expect((next as { locked?: boolean }).locked).toBe(false);
    expect(result.current.status?.locked).toBe(false);
    expect(result.current.error).toBeNull();
    expect(result.current.unlocking).toBe(false);
  });

  it("解锁失败（409 unlock_failed）时设置错误并刷新状态，自动触发只发生一次", async () => {
    mockClient.getCredentialStatus.mockResolvedValue({
      backend: "secret-service",
      reason: "locked",
      detail: "",
      has_secret: true,
      locked: true,
    });
    mockClient.unlockCredentials.mockRejectedValue(
      new VersionConflictError("version conflict", "unlock_failed"),
    );

    const { result } = renderHook(() => useCredentialStatus());
    await waitFor(() => {
      expect(result.current.error).toBe("credentials.unlock_failed");
    });

    expect(result.current.unlocking).toBe(false);
    expect(result.current.status?.locked).toBe(true);
    // 初次拉取 + 解锁失败后 refresh 各一次。
    expect(mockClient.getCredentialStatus).toHaveBeenCalledTimes(2);
    expect(mockClient.unlockCredentials).toHaveBeenCalledTimes(1);
  });

  it("接口抛错时不抛出，按未锁定 / 无状态处理", async () => {
    mockClient.getCredentialStatus.mockRejectedValue(new Error("network down"));

    const { result } = renderHook(() => useCredentialStatus());

    await waitFor(() => {
      expect(result.current.loading).toBe(false);
    });
    expect(result.current.status).toBeNull();
    expect(result.current.error).toBeNull();
  });

  it("接口返回 undefined / 非对象时不抛出、不锁定", async () => {
    mockClient.getCredentialStatus.mockResolvedValue(undefined);

    const { result, unmount } = renderHook(() => useCredentialStatus());
    await waitFor(() => {
      expect(result.current.loading).toBe(false);
    });
    expect(result.current.status).toBeNull();
    unmount();

    mockClient.getCredentialStatus.mockResolvedValue("garbage");
    const second = renderHook(() => useCredentialStatus());
    await waitFor(() => {
      expect(second.result.current.loading).toBe(false);
    });
    expect(second.result.current.status).toBeNull();
  });

  it("getAPIClient() 抛错 / 缺少方法时安全降级", async () => {
    (getAPIClient as ReturnType<typeof vi.fn>).mockImplementation(() => {
      throw new Error("no client");
    });

    const { result } = renderHook(() => useCredentialStatus());
    await waitFor(() => {
      expect(result.current.loading).toBe(false);
    });
    expect(result.current.status).toBeNull();

    (getAPIClient as ReturnType<typeof vi.fn>).mockReturnValue({});
    const second = renderHook(() => useCredentialStatus());
    await waitFor(() => {
      expect(second.result.current.loading).toBe(false);
    });
    expect(second.result.current.status).toBeNull();

    await act(async () => {
      const next = await second.result.current.unlock();
      expect(next).toBeNull();
    });
    expect(second.result.current.error).toBe("credentials.unlock_failed");
  });
});
