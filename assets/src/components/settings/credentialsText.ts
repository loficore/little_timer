/**
 * 凭据不可用时的说明文案选择。
 *
 * 桌面（Linux / Windows / macOS）的出路是修系统密钥服务（gnome-keyring /
 * KWallet / KeePassXC），安卓的出路是重置（Android Keystore 里的硬件主密钥
 * 与磁盘上的密文成对丢失时只有重置能解）。同一段文案不能两边共用 ——
 * 安卓上弹出「可运行 gnome-keyring-daemon」是纯粹的误导。
 *
 * 纯函数，不依赖组件状态，便于单测。
 */

/**
 * 「凭据不可用」的说明文案。
 *
 * @param t 翻译函数（i18n 的 t）
 * @param android 是否安卓平台
 * @returns 对应平台的说明文案
 */
export function credentialsUnavailableDetail(
  t: (key: string) => string,
  android: boolean,
): string {
  return t(
    android
      ? "credentials.unavailable_detail_android"
      : "credentials.unavailable_detail",
  );
}
