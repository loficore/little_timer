// PostCSS 兼容层：把 Tailwind v4 / daisyUI 5 生成的现代 CSS 降级到
// Chrome 92（Android 9 华为 WebView 实测版本）可解析的语法：
//  - @layer 展平（Chrome < 99 会把整个 @layer 块当未知 at-rule 丢弃）
//  - oklch() → rgb()/rgba()（Chrome < 111 不支持）
//  - 选择器列表里剔除 :has() 分支（Chrome < 105；整条列表含无效选择器时旧浏览器会丢弃整条规则）
//  - dvh/svh/lvh → vh（Chrome < 108）
import postcss from "postcss";
import cascadeLayers from "@csstools/postcss-cascade-layers";
import oklabFunction from "@csstools/postcss-oklab-function";

function srgbChannelToByte(lin) {
  const x = Math.max(0, Math.min(1, lin));
  const v = x <= 0.0031308 ? 12.92 * x : 1.055 * Math.pow(x, 1 / 2.4) - 0.055;
  return Math.round(v * 255);
}

function oklchToRgb(L, C, H) {
  const h = (H * Math.PI) / 180;
  const a = C * Math.cos(h);
  const b = C * Math.sin(h);
  const l_ = L + 0.3963377774 * a + 0.2158037573 * b;
  const m_ = L - 0.1055613458 * a - 0.0638541728 * b;
  const s_ = L - 0.0894841775 * a - 1.291485548 * b;
  const l = l_ ** 3;
  const m = m_ ** 3;
  const s = s_ ** 3;
  const r = 4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s;
  const g = -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s;
  const bl = -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s;
  return [srgbChannelToByte(r), srgbChannelToByte(g), srgbChannelToByte(bl)];
}

function splitTopLevelSpaces(inner) {
  const parts = [];
  let cur = "";
  let depth = 0;
  for (const ch of inner) {
    if (ch === "(") depth++;
    if (ch === ")") depth--;
    if (/\s/.test(ch) && depth === 0) {
      if (cur) parts.push(cur);
      cur = "";
    } else {
      cur += ch;
    }
  }
  if (cur) parts.push(cur);
  return parts;
}

function normalizeAlpha(alpha) {
  // 旧浏览器 rgba() alpha 只接受数字：把 6% 这类百分比换成小数
  return alpha.replace(/(\d*\.?\d+)%/g, (_, n) => String(Number(n) / 100));
}

function replaceOklchInValue(value) {
  let out = "";
  let i = 0;
  while (i < value.length) {
    const idx = value.indexOf("oklch(", i);
    if (idx === -1) {
      out += value.slice(i);
      break;
    }
    out += value.slice(i, idx);
    // 找到匹配的右括号
    let depth = 0;
    let j = idx + "oklch(".length;
    for (; j < value.length; j++) {
      if (value[j] === "(") depth++;
      else if (value[j] === ")") {
        if (depth === 0) break;
        depth--;
      }
    }
    if (j >= value.length) {
      out += value.slice(idx);
      break;
    }
    const inner = value.slice(idx + "oklch(".length, j);
    const parts = splitTopLevelSpaces(inner.trim());
    const slash = parts.indexOf("/");
    const colorParts = slash === -1 ? parts : parts.slice(0, slash);
    const alpha = slash === -1 ? null : parts.slice(slash + 1).join(" ");
    if (colorParts.length < 3) {
      out += value.slice(idx, j + 1);
      i = j + 1;
      continue;
    }
    let L = parseFloat(colorParts[0]);
    if (colorParts[0].endsWith("%")) L = L / 100;
    let C = parseFloat(colorParts[1]);
    if (colorParts[1].endsWith("%")) C = (C / 100) * 0.4;
    const H = parseFloat(colorParts[2].replace(/deg$/, ""));
    if (!Number.isFinite(L) || !Number.isFinite(C) || !Number.isFinite(H)) {
      // 分量不是静态数值（例如 calc()）：宁可原样留下让守卫报错，也不要算出垃圾颜色。
      out += value.slice(idx, j + 1);
      i = j + 1;
      continue;
    }
    const [r, g, b] = oklchToRgb(L, C, H);
    out += alpha === null ? `rgb(${r}, ${g}, ${b})` : `rgba(${r}, ${g}, ${b}, ${normalizeAlpha(alpha)})`;
    i = j + 1;
  }
  return out;
}

const oklchFallback = {
  postcssPlugin: "android-compat-oklch-fallback",
  Declaration(decl) {
    if (decl.value.includes("oklch(")) {
      decl.value = replaceOklchInValue(decl.value);
    }
  },
};

function splitSelectorList(selector) {
  const parts = [];
  let cur = "";
  let depth = 0;
  let quote = null;
  for (const ch of selector) {
    if (quote) {
      cur += ch;
      if (ch === quote) quote = null;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      cur += ch;
      continue;
    }
    if (ch === "(" || ch === "[") depth++;
    if (ch === ")" || ch === "]") depth--;
    if (ch === "," && depth === 0) {
      parts.push(cur.trim());
      cur = "";
    } else {
      cur += ch;
    }
  }
  if (cur.trim()) parts.push(cur.trim());
  return parts;
}

const stripHasSelectors = {
  postcssPlugin: "android-compat-strip-has",
  Rule(rule) {
    if (!rule.selector) return;
    if (rule.parent && rule.parent.type === "atrule" && /keyframes$/.test(rule.parent.name)) return;
    if (!rule.selector.includes(":has(")) return;
    const kept = splitSelectorList(rule.selector).filter((s) => !s.includes(":has("));
    if (kept.length === 0) rule.remove();
    else rule.selector = kept.join(", ");
  },
};

const dvhToVh = {
  postcssPlugin: "android-compat-viewport-units",
  Declaration(decl) {
    if (/[dsl]vh\b/.test(decl.value)) {
      decl.value = decl.value.replace(/(\d*\.?\d+)(?:dvh|svh|lvh)\b/g, "$1vh");
    }
  },
};

// 降级后的产物必须不含 Chrome 92 不认的语法，否则等于没降级。
// 任何一条命中都在构建期直接失败（fail fast），而不是装到手机上才发现整页无样式。
const UNSUPPORTED_SELECTOR = /:has\(/;
const UNSUPPORTED_VALUE = /\b(?:oklch|oklab|lab|lch)\(/;
const UNSUPPORTED_VIEWPORT_UNIT = /\b[dsl]vh\b/;

/** 收集产物里 Chrome 92 不认的语法；返回问题描述数组（空数组 = 合规）。 */
export function collectCompatProblems(root) {
  const problems = [];

  root.walkAtRules((atRule) => {
    if (atRule.name === "layer") {
      problems.push(`@layer 未展平：${atRule.params || "(匿名)"}`);
    }
  });

  root.walkRules((rule) => {
    if (rule.selector && UNSUPPORTED_SELECTOR.test(rule.selector)) {
      problems.push(`选择器仍含 :has()：${rule.selector.slice(0, 80)}`);
    }
  });

  root.walkDecls((decl) => {
    if (UNSUPPORTED_VALUE.test(decl.value)) {
      problems.push(`取值仍含现代色彩函数：${decl.prop}: ${decl.value.slice(0, 80)}`);
    }
    if (UNSUPPORTED_VIEWPORT_UNIT.test(decl.value)) {
      problems.push(`取值仍含动态视口单位：${decl.prop}: ${decl.value.slice(0, 80)}`);
    }
    if (decl.value.includes("color-mix(")) {
      // color-mix 只有被 @supports 条件包住才对老内核安全：条件为假时整块被跳过，
      // 而每个 color-mix 声明在 @supports 外都有静态回退。
      let guarded = false;
      for (let parent = decl.parent; parent; parent = parent.parent) {
        if (parent.type === "atrule" && parent.name === "supports" && /color-mix/.test(parent.params)) {
          guarded = true;
          break;
        }
      }
      if (!guarded) {
        problems.push(`color-mix() 未被 @supports 保护：${decl.prop}: ${decl.value.slice(0, 80)}`);
      }
    }
  });

  return [...new Set(problems)];
}

/** 对一段 CSS 做合规检查；不合规就抛错（供构建期插件与独立校验脚本共用）。 */
export function assertCompatCss(cssText, label = "CSS") {
  const problems = collectCompatProblems(postcss.parse(cssText));
  if (problems.length === 0) return;
  throw new Error(
    `postcss.android-compat: ${label} 仍含 Chrome 92 不支持的语法（共 ${problems.length} 类）：\n` +
      problems.slice(0, 20).map((p) => `  - ${p}`).join("\n"),
  );
}

const guardUnsupportedSyntax = {
  postcssPlugin: "android-compat-guard",
  OnceExit(root) {
    const problems = collectCompatProblems(root);
    if (problems.length === 0) return;
    throw new Error(
      `postcss.android-compat: 产物仍含 Chrome 92 不支持的语法（共 ${problems.length} 类）：\n` +
        problems.slice(0, 20).map((p) => `  - ${p}`).join("\n"),
    );
  },
};

export const androidCompatPlugins = [
  cascadeLayers({}),
  oklabFunction({ preserve: false, subFeatures: { colorMix: true } }),
  oklchFallback,
  stripHasSelectors,
  dvhToVh,
  guardUnsupportedSyntax,
];

export default {
  plugins: androidCompatPlugins,
};
