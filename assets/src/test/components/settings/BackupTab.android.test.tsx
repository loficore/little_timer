import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/preact";
import { BackupTab } from "../../../components/settings/BackupTab";
import { t } from "../../../utils/i18n";

const mocks = vi.hoisted(() => ({
  showToastMock: vi.fn(),
}));

// 安卓平台：window.wails 存在 → platformApi 的 isAndroid 为 true。
vi.mock("../../../utils/platformApi", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../../utils/platformApi")>();
  return { ...actual, isAndroid: true };
});

vi.mock("../../../utils/apiClientSingleton", () => ({
  getAPIClient: vi.fn(),
}));

vi.mock("../../../components/common/Toast", () => ({
  showToast: mocks.showToastMock,
}));

import { getAPIClient } from "../../../utils/apiClientSingleton";

const mockApiClient = {
  listBackups: vi.fn(),
  createBackup: vi.fn(),
  restoreBackup: vi.fn(),
  deleteBackup: vi.fn(),
  verifyBackup: vi.fn(),
  getCredentialStatus: vi.fn(),
  resetCredentials: vi.fn(),
  getBackupConfig: vi.fn(),
  updateBackupConfig: vi.fn(),
};

describe("BackupTab（安卓平台的凭据文案）", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    (getAPIClient as ReturnType<typeof vi.fn>).mockReturnValue(mockApiClient);
    mockApiClient.listBackups.mockResolvedValue({ success: true, backups: [] });
  });

  it("凭据不可用时显示安卓文案，不出现桌面 keyring 指引", async () => {
    mockApiClient.getCredentialStatus.mockResolvedValue({
      backend: "unavailable",
      detail: "master key 不在托管中",
      has_secret: true,
    });

    render(
      <BackupTab
        config={{ backup_target_type: "webdav", backup_webdav_url: "http://x" }}
        onChange={vi.fn()}
      />,
    );

    await waitFor(() => {
      // 说明文案与后端 detail 拼在同一段文本里（detail 非空），所以按子串匹配。
      expect(screen.getByText(/Android 密钥库里已经没有对应的主密钥/)).toBeTruthy();
    });
    // 安卓上弹出「可运行 gnome-keyring-daemon / 安装 KWallet」是纯粹的误导。
    expect(screen.queryByText(new RegExp("gnome-keyring|KWallet|KeePassXC|sway", "i"))).toBeNull();
  });

  it("重置按钮在安卓可用（走 Wails 绑定，不再抛 unsupported）", async () => {
    mockApiClient.getCredentialStatus.mockResolvedValue({
      backend: "android-keystore",
      detail: "",
      has_secret: true,
    });
    mockApiClient.resetCredentials.mockResolvedValue(undefined);
    vi.stubGlobal("confirm", vi.fn().mockReturnValue(true));

    render(
      <BackupTab
        config={{ backup_target_type: "webdav", backup_webdav_url: "http://x" }}
        onChange={vi.fn()}
      />,
    );

    await waitFor(() => {
      expect(screen.getByText(t("credentials.reset"))).toBeTruthy();
    });

    screen.getByText(t("credentials.reset")).click();

    await waitFor(() => {
      expect(mockApiClient.resetCredentials).toHaveBeenCalled();
    });
  });
});
