/**
 * 凭据子系统状态 Hook
 *
 * 负责在应用启动时检查系统密钥环是否被锁定，并在用户触发解锁时调用
 * 后端 `POST /api/credentials/unlock`（会弹出桌面原生解锁对话框）。
 *
 * 防御性要求：很多既有单测没有 mock 凭据接口，因此这里对
 * `getAPIClient()` 抛错、接口缺失、接口报错、返回值非对象等一律按
 * “未锁定 / 无状态”静默处理，不 throw、不 toast。
 */

import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { getAPIClient } from "../utils/apiClientSingleton";
import { VersionConflictError } from "../utils/apiClient";
import { t } from "../utils/i18n";
import type { CredentialStatus } from "../types/api";

export interface UseCredentialStatusReturn {
  /** 最近一次拿到的凭据状态；未拿到时为 null。 */
  status: CredentialStatus | null;
  /** 首次状态检查是否仍在进行。 */
  loading: boolean;
  /** 重新拉取凭据状态（失败静默）。 */
  refresh: () => Promise<void>;
  /** 触发系统密钥环解锁；成功返回最新状态，失败返回 null。 */
  unlock: () => Promise<CredentialStatus | null>;
  /** 解锁请求是否进行中（原生对话框可能等待用户操作）。 */
  unlocking: boolean;
  /** 解锁失败的用户可读错误文案；无错误时为 null。 */
  error: string | null;
}

interface CredentialClient {
  getCredentialStatus?: () => Promise<CredentialStatus | null | undefined>;
  unlockCredentials?: () => Promise<CredentialStatus | null | undefined>;
}

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null;

/** 安全地取 API 客户端；取不到或抛错时返回 null。 */
const resolveClient = (): CredentialClient | null => {
  try {
    const client = typeof getAPIClient === "function" ? getAPIClient() : undefined;
    return isObject(client) ? (client as unknown as CredentialClient) : null;
  } catch {
    return null;
  }
};

export const useCredentialStatus = (): UseCredentialStatusReturn => {
  const [status, setStatus] = useState<CredentialStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [unlocking, setUnlocking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const aliveRef = useRef(true);

  useEffect(() => {
    aliveRef.current = true;
    return () => {
      aliveRef.current = false;
    };
  }, []);

  const refresh = useCallback(async () => {
    const client = resolveClient();
    if (!client || typeof client.getCredentialStatus !== "function") {
      if (aliveRef.current) setLoading(false);
      return;
    }
    try {
      const next = await client.getCredentialStatus();
      if (!aliveRef.current) return;
      setStatus(isObject(next) ? (next as unknown as CredentialStatus) : null);
    } catch {
      // 接口报错 / 未实现 / 网络失败一律视为“无状态”，不影响页面。
      if (aliveRef.current) setStatus(null);
    } finally {
      if (aliveRef.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const unlock = useCallback(async (): Promise<CredentialStatus | null> => {
    const client = resolveClient();
    if (!client || typeof client.unlockCredentials !== "function") {
      if (aliveRef.current) setError(t("credentials.unlock_failed"));
      return null;
    }
    if (aliveRef.current) {
      setUnlocking(true);
      setError(null);
    }
    try {
      const next = await client.unlockCredentials();
      const normalized = isObject(next) ? (next as unknown as CredentialStatus) : null;
      if (aliveRef.current && normalized) setStatus(normalized);
      if (aliveRef.current) setError(null);
      return normalized;
    } catch (err) {
      const isUnlockFailed =
        err instanceof VersionConflictError && err.code === "unlock_failed";
      const message = isUnlockFailed
        ? t("credentials.unlock_failed")
        : err instanceof Error && err.message
          ? err.message
          : t("credentials.unlock_failed");
      if (aliveRef.current) setError(message);
      // 解锁失败后同步一次真实状态（用户可能取消，或解锁后仍锁定）。
      await refresh();
      return null;
    } finally {
      if (aliveRef.current) setUnlocking(false);
    }
  }, [refresh]);

  // 启动时一发现密钥环锁定就**主动**弹一次系统原生解锁对话框（KWallet 的
  // 钱包解锁框 / gnome-keyring 的口令框）—— 这是用户要的"主动弹出"。
  // 只自动触发一次：用户取消后不再反复弹，改由界面里的弹窗给手动重试入口。
  const autoUnlockTriedRef = useRef(false);
  useEffect(() => {
    if (autoUnlockTriedRef.current) return;
    if (status?.locked !== true) return;
    autoUnlockTriedRef.current = true;
    void unlock();
  }, [status, unlock]);

  return { status, loading, refresh, unlock, unlocking, error };
};
