#!/usr/bin/env node
/**
 * i18n 校验脚本（JSON）
 *
 * 检查内容:
 * 1. 各语言文件能否被 JSON.parse（格式正确性）
 * 2. 各语言版本中的 key 是否同步（缺失 / 多余）
 *
 * 语言文件自 2026-12 起从 TOML 换成 JSON（构建期一次性转换，
 * 运行时不再依赖 TOML 解析器），所以格式检查改为 JSON 解析，
 * key 同步检查沿用原来的递归展平逻辑。
 */

import fs from "node:fs";
import path from "node:path";

const I18N_DIR = path.join(import.meta.dirname, "..", "assets", "i18n");
const LANGUAGES = ["zh", "en", "jp"];

function flattenKeys(obj, prefix = []) {
  const keys = [];

  for (const [key, value] of Object.entries(obj)) {
    const currentPath = [...prefix, key];

    if (value && typeof value === "object" && !Array.isArray(value)) {
      keys.push(...flattenKeys(value, currentPath));
    } else {
      keys.push(currentPath.join("."));
    }
  }

  return keys;
}

async function main() {
  console.log("🔍 检查 i18n 文件...\n");

  const allKeys = new Set();
  const languageKeys = {};
  let parseFailed = false;

  for (const lang of LANGUAGES) {
    const filePath = path.join(I18N_DIR, `${lang}.json`);

    if (!fs.existsSync(filePath)) {
      console.error(`❌ 找不到文件: ${filePath}`);
      process.exit(1);
    }

    const content = fs.readFileSync(filePath, "utf-8");

    console.log(`📄 检查 ${lang}.json 格式...`);

    let parsed;
    try {
      parsed = JSON.parse(content);
    } catch (err) {
      console.error(`  ❌ JSON 解析失败: ${err.message}`);
      parseFailed = true;
      continue;
    }

    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      console.error("  ❌ 顶层必须是一个对象");
      parseFailed = true;
      continue;
    }

    console.log("  ✅ 格式正确");

    const keys = flattenKeys(parsed);
    languageKeys[lang] = new Set(keys);

    for (const key of keys) {
      allKeys.add(key);
    }
  }

  if (parseFailed) {
    console.log("\n❌ i18n 格式检查未通过");
    process.exit(1);
  }

  console.log("\n📊 检查 key 同步情况...");

  const totalKeys = allKeys.size;
  let missingCount = 0;
  let extraCount = 0;

  for (const lang of LANGUAGES) {
    const keys = languageKeys[lang];
    const missing = [...allKeys].filter((k) => !keys.has(k));
    const extra = [...keys].filter((k) => !allKeys.has(k));

    console.log(`\n${lang}.json:`);
    console.log(`  总 key 数: ${keys.size} / ${totalKeys}`);

    if (missing.length > 0) {
      missingCount += missing.length;
      console.log(`  ❌ 缺失 ${missing.length} 个 key:`);
      for (const k of missing.slice(0, 10)) {
        console.log(`    - ${k}`);
      }
      if (missing.length > 10) {
        console.log(`    ... 还有 ${missing.length - 10} 个`);
      }
    } else {
      console.log("  ✅ 无缺失");
    }

    if (extra.length > 0) {
      extraCount += extra.length;
      console.log(`  ⚠️  多出 ${extra.length} 个 key:`);
      for (const k of extra.slice(0, 10)) {
        console.log(`    + ${k}`);
      }
      if (extra.length > 10) {
        console.log(`    ... 还有 ${extra.length - 10} 个`);
      }
    }
  }

  console.log("\n📈 总结:");
  console.log(`  总 key 数: ${totalKeys}`);
  console.log(`  缺失 key: ${missingCount}`);
  console.log(`  多余 key: ${extraCount}`);

  if (missingCount > 0 || extraCount > 0) {
    console.log("\n❌ i18n 同步检查未通过");
    process.exit(1);
  } else {
    console.log("\n✅ i18n 同步检查通过");
    process.exit(0);
  }
}

main();
