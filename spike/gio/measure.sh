#!/usr/bin/env bash
# PSS measurement for the Gio spike, same methodology as spike/qt-widgets:
# /proc/<pid>/smaps_rollup Pss + /proc/<pid>/status VmRSS, sampled at
# 2/5/10/15/20s, median of the last 3 samples per run.
#
# Because a single run has ~10% run-to-run variance (learned in the Qt spike),
# this script runs N rounds (default 3) and reports the range as well.
#
# Usage: measure.sh [--runs N] [--out <file>]
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)

RUNS=3
OUT_FILE=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --runs)
      RUNS=${2:-3}
      shift 2
      ;;
    --out)
      OUT_FILE=${2:-}
      [[ -n "$OUT_FILE" ]] || { echo "usage: $0 [--runs N] [--out <file>]" >&2; exit 2; }
      shift 2
      ;;
    *)
      echo "usage: $0 [--runs N] [--out <file>]" >&2
      exit 2
      ;;
  esac
done

TMP_OUT=$(mktemp)
XVFB_PID=""
APP_CONTAINER=""

cleanup() {
  if [[ -n "$XVFB_PID" ]]; then
    kill "$XVFB_PID" 2>/dev/null || true
    wait "$XVFB_PID" 2>/dev/null || true
  fi
  if [[ -n "$APP_CONTAINER" ]]; then
    podman rm -f "$APP_CONTAINER" >/dev/null 2>&1 || true
  fi
  rm -f "$TMP_OUT"
}
trap cleanup EXIT

if [[ -S /tmp/.X11-unix/X98 ]]; then
  echo "error: display :98 is already in use" >&2
  exit 1
fi
Xvfb :98 -screen 0 1280x800x24 -ac >/dev/null 2>&1 &
XVFB_PID=$!
for _ in $(seq 1 50); do
  [[ -S /tmp/.X11-unix/X98 ]] && break
  sleep 0.1
done
if [[ ! -S /tmp/.X11-unix/X98 ]]; then
  echo "error: Xvfb :98 failed to start" >&2
  exit 1
fi

for run in $(seq 1 "$RUNS"); do
  APP_CONTAINER="lt-gio-spike-measure-$$-$run"
  export CONTAINER_NAME="$APP_CONTAINER"
  export DISPLAY=:98
  "$HERE/run.sh" bash -c '
set -euo pipefail
cd spike/gio
./bin/gio-spike >/tmp/gio-spike-measure.log 2>&1 &
APP=$!
trap "kill $APP 2>/dev/null || true" EXIT
sleep 2
for t in 2 5 10 15 20; do
  case "$t" in
    2) sleep 0 ;;
    5) sleep 3 ;;
    10|15|20) sleep 5 ;;
  esac
  pss=$(awk "/^Pss:/ {print \$2}" "/proc/$APP/smaps_rollup")
  rss=$(awk "/^VmRSS:/ {print \$2}" "/proc/$APP/status")
  echo "SAMPLE t=$t PSS_KB=$pss RSS_KB=$rss"
done
kill "$APP" 2>/dev/null || true
wait "$APP" 2>/dev/null || true
' 2>&1 | tee -a "$TMP_OUT" | sed "s/^/run$run /"
  # in case the container logs an error
  grep -q "SAMPLE t=20" "$TMP_OUT" || { echo "run $run produced no samples" >&2; exit 1; }
done

echo "--- summary"
SUMMARY=$(python3 - "$TMP_OUT" "$RUNS" <<'PY'
import re, statistics, sys
path, runs = sys.argv[1], int(sys.argv[2])
lines = open(path, errors="ignore").read().splitlines()
samples = []
for line in lines:
    m = re.search(r"SAMPLE t=(\d+) PSS_KB=(\d+) RSS_KB=(\d+)", line)
    if m:
        samples.append((int(m.group(1)), int(m.group(2)), int(m.group(3))))
if len(samples) != runs * 5:
    sys.exit(f"expected {runs*5} samples, got {len(samples)}: {samples}")
per_run = []
for r in range(runs):
    chunk = samples[r * 5:(r + 1) * 5]
    last = chunk[-3:]
    pss_mb = statistics.median(x[1] for x in last) / 1024.0
    rss_mb = statistics.median(x[2] for x in last) / 1024.0
    per_run.append((pss_mb, rss_mb))
    print(f"RUN {r+1} PSS_MB={pss_mb:.1f} RSS_MB={rss_mb:.1f}")
psss = [p for p, _ in per_run]
rsss = [r for _, r in per_run]
print(f"PLATFORM=gio-linux PSS_MB={statistics.median(psss):.1f} RSS_MB={statistics.median(rsss):.1f}")
print(f"RANGE PSS_MB={min(psss):.1f}-{max(psss):.1f} RSS_MB={min(rsss):.1f}-{max(rsss):.1f}")
PY
)
echo "$SUMMARY"
if [[ -n "$OUT_FILE" ]]; then
  { cat "$TMP_OUT"; echo "--- summary"; echo "$SUMMARY"; } > "$OUT_FILE"
fi
