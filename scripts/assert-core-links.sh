#!/usr/bin/env bash
# 核心二进制不允许链接 GTK/WebKit —— 链上就意味着轻量态地板从 25 MB 变 110 MB，
# 功能上却「看不出来」，只有 readelf 能抓住。
#
# 用法：scripts/assert-core-links.sh <binary>
set -euo pipefail

bin="${1:?usage: assert-core-links.sh <binary>}"
[ -f "$bin" ] || { echo "error: no such file: $bin" >&2; exit 1; }
command -v readelf >/dev/null 2>&1 || { echo "error: readelf not found" >&2; exit 1; }
if ! needed="$(readelf -d "$bin" 2>/dev/null)"; then
    echo "error: readelf -d failed on $bin (not an ELF binary?)" >&2
    exit 2
fi

if printf '%s\n' "$needed" | grep -qE 'NEEDED.*(webkit2gtk|libgtk-3|libjavascriptcoregtk)'; then
    echo "FAIL: $bin 链接了 WebKit/GTK" >&2
    printf '%s\n' "$needed" | awk '/NEEDED/ {print "  " $NF}' >&2
    exit 1
fi
echo "OK: $bin 未链接 GTK/WebKit"
