#!/usr/bin/env bash
# Measure Android memory of an installed app package (PSS, like the Linux spike).
#
# Usage: measure-android.sh <package> [apk-to-install]
#
#   package       application id, e.g. org.qtproject.example
#   apk           optional APK to install (reinstall) before measuring
#
# Output: stdout lines "SAMPLE t=<s> PSS_KB=<n> RSS_KB=<n> PROCS=<n>" plus a
# "PLATFORM=android PSS_MB=<n> RSS_MB=<n> PROCS=<n>" summary (median of the
# last 3 samples). Raw dumps are written next to the APK / into $OUT_DIR.
set -euo pipefail

ADB=${ADB:-$HOME/.local/share/android/Sdk/platform-tools/adb}
PKG=${1:?usage: $0 <package> [apk]}
APK=${2:-}
OUT_DIR=${OUT_DIR:-/mnt/cache/tmp/opencode/qt-spike/android-measure}
mkdir -p "$OUT_DIR"

if [[ -n "$APK" ]]; then
  echo "=== install $APK"
  "$ADB" install -r -g "$APK"
fi

echo "=== launch $PKG"
"$ADB" shell am force-stop "$PKG" || true
"$ADB" shell monkey -p "$PKG" -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1 \
  || "$ADB" shell am start -n "$PKG/org.qtproject.qt.android.bindings.QtActivity" || true

sample() {
  local t=$1
  local raw="$OUT_DIR/meminfo-$t.txt"
  "$ADB" shell dumpsys meminfo "$PKG" > "$raw" 2>&1 || true
  # "TOTAL PSS:" appears once per process block; sum them.
  local pss rss procs
  pss=$(awk '/^ *TOTAL PSS:/ {sum += $3} END {print sum+0}' "$raw")
  rss=$(awk '/^ *TOTAL RSS:/ {sum += $3} END {print sum+0}' "$raw")
  procs=$(grep -c '^ *TOTAL PSS:' "$raw" || true)
  echo "SAMPLE t=$t PSS_KB=$pss RSS_KB=$rss PROCS=$procs"
}

sleep 2
sample 2
sleep 3
sample 5
sleep 5
sample 10
sleep 5
sample 15
sleep 5
sample 20

echo "--- process list"
"$ADB" shell ps -A | grep -E "${PKG%%.*}|webview|chrome" || true

echo "--- summary"
python3 - "$OUT_DIR" <<'PY'
import re, statistics, sys, pathlib
d = pathlib.Path(sys.argv[1])
samples = []
for f in sorted(d.glob("meminfo-*.txt"), key=lambda p: int(p.stem.split("-")[1])):
    t = int(f.stem.split("-")[1])
    text = f.read_text(errors="ignore")
    pss = sum(int(m.group(1)) for m in re.finditer(r"^\s*TOTAL PSS:\s+(\d+)", text, re.M))
    rss = sum(int(m.group(1)) for m in re.finditer(r"^\s*TOTAL RSS:\s+(\d+)", text, re.M))
    procs = len(re.findall(r"^\s*TOTAL PSS:", text, re.M))
    if pss:
        samples.append((t, pss, rss, procs))
if len(samples) < 3:
    sys.exit(f"not enough samples: {samples}")
last = samples[-3:]
pss_mb = statistics.median(x[1] for x in last) / 1024.0
rss_mb = statistics.median(x[2] for x in last) / 1024.0
procs = max(x[3] for x in last)
print(f"PLATFORM=android PSS_MB={pss_mb:.1f} RSS_MB={rss_mb:.1f} PROCS={procs}")
PY
