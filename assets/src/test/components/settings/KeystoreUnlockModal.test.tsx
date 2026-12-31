import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent } from "@testing-library/preact";
import { KeystoreUnlockModal } from "../../../components/settings/KeystoreUnlockModal";

vi.mock("../../../utils/i18n", () => ({ t: (key: string) => key }));

describe("KeystoreUnlockModal", () => {
  it("locked=true 时渲染弹窗与两个按钮", () => {
    render(
      <KeystoreUnlockModal
        status={{ backend: "secret-service", reason: "locked", detail: "", has_secret: true, locked: true }}
        unlocking={false}
        error={null}
        onUnlock={vi.fn()}
      />,
    );

    expect(screen.getByTestId("keystore-unlock-modal")).toBeTruthy();
    expect(screen.getByRole("dialog").textContent).toContain("credentials.locked_title");
    expect(screen.getByRole("dialog").textContent).toContain("credentials.locked_detail");
    expect(screen.getByRole("dialog").textContent).toContain("credentials.locked_sync_hint");
    expect(screen.getByTestId("keystore-unlock-submit")).toBeTruthy();
    expect(screen.getByTestId("keystore-unlock-later")).toBeTruthy();
    expect(screen.queryByTestId("keystore-unlock-error")).toBeNull();
  });

  it("点击「稍后」关闭弹窗", () => {
    render(
      <KeystoreUnlockModal
        status={{ backend: "secret-service", reason: "locked", detail: "", has_secret: true, locked: true }}
        unlocking={false}
        error={null}
        onUnlock={vi.fn()}
      />,
    );

    expect(screen.getByTestId("keystore-unlock-modal")).toBeTruthy();
    fireEvent.click(screen.getByTestId("keystore-unlock-later"));
    expect(screen.queryByTestId("keystore-unlock-modal")).toBeNull();
  });

  it("点击解锁调用 onUnlock，并在 loading 时禁用按钮", () => {
    const onUnlock = vi.fn();
    const { rerender } = render(
      <KeystoreUnlockModal
        status={{ backend: "secret-service", reason: "locked", detail: "", has_secret: true, locked: true }}
        unlocking={false}
        error={null}
        onUnlock={onUnlock}
      />,
    );

    fireEvent.click(screen.getByTestId("keystore-unlock-submit"));
    expect(onUnlock).toHaveBeenCalledTimes(1);

    rerender(
      <KeystoreUnlockModal
        status={{ backend: "secret-service", reason: "locked", detail: "", has_secret: true, locked: true }}
        unlocking={true}
        error={null}
        onUnlock={onUnlock}
      />,
    );
    const submit = screen.getByTestId("keystore-unlock-submit") as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
  });

  it("显示解锁失败错误", () => {
    render(
      <KeystoreUnlockModal
        status={{ backend: "secret-service", reason: "locked", detail: "", has_secret: true, locked: true }}
        unlocking={false}
        error="credentials.unlock_failed"
        onUnlock={vi.fn()}
      />,
    );

    const errorNode = screen.getByTestId("keystore-unlock-error");
    expect(errorNode.className).toContain("alert-warning");
    expect(errorNode.textContent).toContain("credentials.unlock_failed");
  });

  it("locked=false / 未定义时不渲染", () => {
    const { rerender } = render(
      <KeystoreUnlockModal
        status={{ backend: "secret-service", detail: "", has_secret: false, locked: false }}
        unlocking={false}
        error={null}
        onUnlock={vi.fn()}
      />,
    );
    expect(screen.queryByTestId("keystore-unlock-modal")).toBeNull();

    rerender(
      <KeystoreUnlockModal
        status={{ backend: "secret-service", detail: "", has_secret: false }}
        unlocking={false}
        error={null}
        onUnlock={vi.fn()}
      />,
    );
    expect(screen.queryByTestId("keystore-unlock-modal")).toBeNull();

    rerender(
      <KeystoreUnlockModal status={null} unlocking={false} error={null} onUnlock={vi.fn()} />,
    );
    expect(screen.queryByTestId("keystore-unlock-modal")).toBeNull();
  });
});
