#!/usr/bin/env bash
# Measure Android memory of an installed app package (PSS, like the Linux spike).
#
# Usage: measure-android.sh <package> [apk-to-install]
#
#   package       application id, e.g. org.qtproject.example.qt_widgets
#   apk           optional APK to install (reinstall) before measuring
#
# Samples a cold start, an idle period and a tap interaction. Output:
#   SAMPLE t=<s> PSS_KB=<n> RSS_KB=<n> PROCS=<n>
#   PLATFORM=android PSS_MB=<n> RSS_MB=<n> PROCS=<n>   (median of the last 3)
# plus the per-category breakdown of the last dump (Java/Native Heap, Code,
# Graphics, ...). Raw dumps are written to $OUT_DIR.
#
# PSS source: `dumpsys meminfo <pkg>`.
#   * Android 9+ : per-process "TOTAL PSS: <kb>" lines.
#   * Android 8  : per-process "TOTAL <pss> <dirty> <clean> <swap>" rows
#                  (inside the "** MEMINFO in pid ... **" blocks).
# RSS source: `ps -A` (field 5), because Android 8 has no "TOTAL RSS:" line.
set -euo pipefail

ADB=${ADB:-adb}
PKG=${1:?usage: $0 <package> [apk]}
APK=${2:-}
OUT_DIR=${OUT_DIR:-/mnt/cache/tmp/opencode/qt-spike/android-measure}
TAP_X=${TAP_X:-540}          # screen coordinates of the "start" button
TAP_Y=${TAP_Y:-643}
mkdir -p "$OUT_DIR"
# start from a clean slate: the summary below globs every dump in OUT_DIR
rm -f "$OUT_DIR"/meminfo-*.txt "$OUT_DIR"/ps-*.txt

if [[ -n "$APK" ]]; then
  echo "=== install $APK"
  "$ADB" install -r -g "$APK"
fi

echo "=== launch $PKG"
"$ADB" shell am force-stop "$PKG" || true
sleep 1
"$ADB" shell monkey -p "$PKG" -c android.intent.category.LAUNCHER 1 >/dev/null 2>&1 \
  || "$ADB" shell am start -n "$PKG/org.qtproject.qt.android.bindings.QtActivity" || true

sample() {
  local t=$1
  local raw="$OUT_DIR/meminfo-$t.txt"
  "$ADB" shell dumpsys meminfo "$PKG" > "$raw" 2>&1 || true
  "$ADB" shell ps -A > "$OUT_DIR/ps-$t.txt" 2>&1 || true
  python3 - "$raw" "$OUT_DIR/ps-$t.txt" "$PKG" "$t" <<'PY'
import re, sys
raw, ps, pkg, t = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]
text = open(raw, errors="ignore").read()

pss = 0
procs = 0
for block in text.split("** MEMINFO in pid")[1:]:
    m = re.search(r"^\s*TOTAL PSS:\s+(\d+)", block, re.M)
    if m:
        pss += int(m.group(1)); procs += 1; continue
    m = re.search(r"^\s*TOTAL\s+(\d+)\s+\d+\s+\d+\s+\d+", block, re.M)
    if m:
        pss += int(m.group(1)); procs += 1

rss = 0
for line in open(ps, errors="ignore").read().splitlines()[1:]:
    f = line.split()
    if len(f) >= 5 and f[-1].startswith(pkg):
        rss += int(f[4])

print(f"SAMPLE t={t} PSS_KB={pss} RSS_KB={rss} PROCS={procs}")
PY
}

# cold start -> first frame
sample 1
# idle
sleep 30
sample 31
# interaction: tap the "start" button twice
"$ADB" shell input tap "$TAP_X" "$TAP_Y" || true
sleep 2
sample 33
"$ADB" shell input tap "$TAP_X" "$TAP_Y" || true
sleep 3
sample 36

echo "--- process list"
"$ADB" shell ps -A | grep -E "${PKG%%.*}|webview|chrome" || true

echo "--- summary"
python3 - "$OUT_DIR" "$PKG" <<'PY'
import re, statistics, sys, pathlib
d = pathlib.Path(sys.argv[1])
pkg = sys.argv[2]
samples = []
for f in sorted(d.glob("meminfo-*.txt"), key=lambda p: int(p.stem.split("-")[1])):
    t = int(f.stem.split("-")[1])
    text = f.read_text(errors="ignore")
    pss = 0
    for block in text.split("** MEMINFO in pid")[1:]:
        m = re.search(r"^\s*TOTAL PSS:\s+(\d+)", block, re.M) or \
            re.search(r"^\s*TOTAL\s+(\d+)\s+\d+\s+\d+\s+\d+", block, re.M)
        if m:
            pss += int(m.group(1))
    ps = d / f"ps-{t}.txt"
    rss = 0
    if ps.exists():
        for line in ps.read_text(errors="ignore").splitlines()[1:]:
            fl = line.split()
            if len(fl) >= 5 and fl[-1].startswith(pkg):
                rss += int(fl[4])
    if pss:
        samples.append((t, pss, rss))

if len(samples) < 3:
    sys.exit(f"not enough samples: {samples}")
last = samples[-3:]
print(f"PLATFORM=android PSS_MB={statistics.median(x[1] for x in last)/1024:.1f} "
      f"RSS_MB={statistics.median(x[2] for x in last)/1024:.1f} PROCS=1")
print("SAMPLES " + " ".join(f"t={t}:{p/1024:.1f}MB" for t, p, _ in samples))

# category breakdown of the newest dump
newest = max(d.glob("meminfo-*.txt"), key=lambda p: int(p.stem.split("-")[1]))
text = newest.read_text(errors="ignore")
m = re.search(r"App Summary(.*?)TOTAL:\s+(\d+)", text, re.S)
if m:
    for line in m.group(1).splitlines():
        line = line.strip()
        if ":" in line and re.search(r"\d", line):
            k, v = line.split(":", 1)
            print(f"BRK {k.strip()}={v.strip().split()[0]}")
    print(f"BRK TOTAL={m.group(2)}")
PY
