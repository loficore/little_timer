import type { FunctionalComponent } from "preact";
import { useState } from "preact/hooks";
import { Modal } from "../common/Modal";
import { t } from "../../utils/i18n";
import type { CredentialStatus } from "../../types/api";

export interface KeystoreUnlockModalProps {
  /** 当前凭据状态；只有 `locked === true` 时才渲染弹窗。 */
  status: CredentialStatus | null;
  /** 解锁请求进行中（原生解锁对话框等待用户操作）。 */
  unlocking: boolean;
  /** 解锁失败的错误文案。 */
  error: string | null;
  /** 触发解锁（调用 hook 的 unlock）。 */
  onUnlock: () => void | Promise<unknown>;
}

/**
 * KeystoreUnlockModal —— 系统密钥环被锁定时的解锁引导弹窗。
 *
 * 仅在 `status?.locked === true` 且用户未点过「稍后再说」时渲染。
 * 使用共用壳 Modal（visual-design-spec R7），遮罩走主题 token。
 */
export const KeystoreUnlockModal: FunctionalComponent<KeystoreUnlockModalProps> = ({
  status,
  unlocking,
  error,
  onUnlock,
}) => {
  // 本次会话内用户选择「稍后再说」后不再自动弹出（纯组件内状态）。
  const [dismissed, setDismissed] = useState(false);

  if (status?.locked !== true || dismissed) return null;

  const close = () => setDismissed(true);

  return (
    <Modal
      title={t("credentials.locked_title")}
      onClose={close}
      testId="keystore-unlock-modal"
      footer={
        <>
          <button
            type="button"
            className="btn btn-ghost"
            data-testid="keystore-unlock-later"
            onClick={close}
          >
            {t("credentials.unlock_later")}
          </button>
          <button
            type="button"
            className="btn btn-primary"
            data-testid="keystore-unlock-submit"
            disabled={unlocking}
            onClick={() => {
              void onUnlock();
            }}
          >
            {unlocking && <span className="loading loading-spinner loading-sm" />}
            {t("credentials.unlock_action")}
          </button>
        </>
      }
    >
      <div className="space-y-3 text-sm">
        <p className="m-0 text-[var(--my-on-surface)]">{t("credentials.locked_detail")}</p>
        <p className="m-0 text-[var(--my-on-surface-variant)]">
          {t("credentials.locked_sync_hint")}
        </p>
        {error && (
          <div
            className="alert alert-warning"
            role="alert"
            data-testid="keystore-unlock-error"
          >
            <span>{error}</span>
          </div>
        )}
      </div>
    </Modal>
  );
};
