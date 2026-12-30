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

  it("unlock() 成功后用返回状态覆盖 status", async () => {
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
      expect(result.current.status?.locked).toBe(true);
    });

    let next: unknown;
    await act(async () => {
      next = await result.current.unlock();
    });

    expect(mockClient.unlockCredentials).toHaveBeenCalledTimes(1);
    expect((next as { locked?: boolean }).locked).toBe(false);
    expect(result.current.status?.locked).toBe(false);
    expect(result.current.error).toBeNull();
    expect(result.current.unlocking).toBe(false);
  });

  it("unlock() 遇到 unlock_failed 的 409 时设置错误并触发 refresh", async () => {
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
      expect(result.current.status?.locked).toBe(true);
    });
    expect(mockClient.getCredentialStatus).toHaveBeenCalledTimes(1);

    await act(async () => {
      await result.current.unlock();
    });

    expect(result.current.error).toBe("credentials.unlock_failed");
    expect(result.current.unlocking).toBe(false);
    expect(result.current.status?.locked).toBe(true);
    expect(mockClient.getCredentialStatus).toHaveBeenCalledTimes(2);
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
