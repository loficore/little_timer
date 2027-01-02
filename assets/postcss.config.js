import { androidCompatPlugins } from "./postcss.android-compat.mjs";

// Tailwind v4 / daisyUI 5 产出的 CSS 现代语法超出 Android 9 WebView（Chrome 92）支持范围；
// 需要兼容老内核时用 ANDROID_COMPAT=1 打开降级（@layer / oklch / :has / dvh），
// 详见 postcss.android-compat.mjs。默认关闭，保持 web / 桌面端的现代 CSS。
const compatEnabled = process.env.ANDROID_COMPAT === "1";

export default {
  plugins: compatEnabled ? androidCompatPlugins : [],
};
