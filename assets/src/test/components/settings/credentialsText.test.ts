import { describe, it, expect } from "vitest";
import { credentialsUnavailableDetail } from "../../../components/settings/credentialsText";

describe("credentialsUnavailableDetail", () => {
  // 桌面文案指向系统密钥服务（gnome-keyring / KWallet / KeePassXC）。
  const t = (key: string) => key;

  it("桌面取桌面键", () => {
    expect(credentialsUnavailableDetail(t, false)).toBe("credentials.unavailable_detail");
  });

  it("安卓取安卓键", () => {
    expect(credentialsUnavailableDetail(t, true)).toBe("credentials.unavailable_detail_android");
  });

  // 安卓文案不得出现桌面专属的出路指引——那在安卓上是纯粹的误导。
  it("安卓键文案不含 gnome-keyring / KWallet / KeePassXC", async () => {
    const { t: realT } = await import("../../../utils/i18n");
    const detail = credentialsUnavailableDetail(realT, true);
    expect(detail).not.toMatch(/gnome-keyring|KWallet|KeePassXC|sway/i);
  });

  it("桌面键文案保留 gnome-keyring / KWallet / KeePassXC 指引", async () => {
    const { t: realT } = await import("../../../utils/i18n");
    const detail = credentialsUnavailableDetail(realT, false);
    expect(detail).toMatch(/gnome-keyring/);
    expect(detail).toMatch(/KWallet/);
  });
});
