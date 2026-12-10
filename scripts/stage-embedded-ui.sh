#!/usr/bin/env bash
# 把 assets/dist 同步到 cmd/server/assets，供 -tags embed_ui 嵌入。
# 只替换 index.html / fonts / audio / i18n，保留 Wails 生成的 bindings/。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SRC="$ROOT/assets/dist"
DST="$ROOT/neo-src/cmd/server/assets"

if [ ! -f "$SRC/index.html" ]; then
    echo "missing $SRC/index.html; run 'cd assets && pnpm run build' first" >&2
    exit 1
fi
if [ ! -d "$SRC/fonts" ]; then
    echo "missing $SRC/fonts" >&2
    exit 1
fi
# 音频是必需运行时依赖：前端按 /audio/*.mp3 绝对路径加载，而 ui.go 对缺失文件
# 回退 index.html（200 + text/html），缺了不会 404，只会让 embed 包静默无声。
# 因此这里与 fonts 一样硬失败，不做「源不存在就跳过」。
if [ ! -d "$SRC/audio" ] || [ ! -f "$SRC/audio/clock.mp3" ] || [ ! -f "$SRC/audio/ding.mp3" ]; then
    echo "missing $SRC/audio (clock.mp3 / ding.mp3)" >&2
    exit 1
fi

mkdir -p "$DST"
cp -f "$SRC/index.html" "$DST/index.html"
rm -rf "$DST/fonts"
cp -a "$SRC/fonts" "$DST/fonts"
# 音频在 assets/public/audio 下，Vite 原样拷到 dist/audio（不内联进 index.html）。
# 上面已确认存在，这里无条件同步；旧残留先清掉。
rm -rf "$DST/audio"
cp -a "$SRC/audio" "$DST/audio"
# i18n/*.json 由 Vite 作为构建期资源内联进 index.html（2026-12 起不再有运行时
# TOML 解析），dist/ 也不再产出 i18n 目录。这里只清掉上一轮的残留，
# 不再做拷贝；将来若改回按语言懒加载，需要在这里加回来。
rm -rf "$DST/i18n"
if [ -d "$SRC/i18n" ]; then
    cp -a "$SRC/i18n" "$DST/i18n"
fi

echo "staged embedded UI: $DST"
