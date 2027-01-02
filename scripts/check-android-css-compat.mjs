#!/usr/bin/env node
// 校验 Android 产物（内联了 CSS 的 index.html）里不含 Chrome 92 不支持的语法。
// 用法: node scripts/check-android-css-compat.mjs <index.html> [...]
//
// 这是 postcss.android-compat.mjs 里构建期守卫的第二道闸：守卫跑在压缩之前，
// 这里跑在「真正要进 APK 的那个文件」上。
import { readFileSync } from "node:fs";
import { assertCompatCss } from "../assets/postcss.android-compat.mjs";

const targets = process.argv.slice(2);
if (targets.length === 0) {
  console.error("用法: node scripts/check-android-css-compat.mjs <index.html> [...]");
  process.exit(2);
}

let checked = 0;
for (const target of targets) {
  const html = readFileSync(target, "utf8");
  const styleBlocks = [...html.matchAll(/<style\b[^>]*>([\s\S]*?)<\/style>/gi)].map((m) => m[1]);
  if (styleBlocks.length === 0) {
    console.error(`✗ ${target}: 没有找到内联 <style> 块`);
    process.exit(1);
  }
  styleBlocks.forEach((css, index) => {
    assertCompatCss(css, `${target} <style#${index}>`);
  });
  checked += styleBlocks.length;
}

console.log(`✓ Android CSS 兼容校验通过：${targets.length} 个文件 / ${checked} 个 <style> 块`);
