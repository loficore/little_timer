#!/usr/bin/env bash
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)

PLATFORM=xcb
OUT_FILE=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    xcb|offscreen)
      PLATFORM=$1
      shift
      ;;
    --out)
      OUT_FILE=${2:-}
      if [[ -z "$OUT_FILE" ]]; then
        echo "usage: $0 [xcb|offscreen] [--out <file>]" >&2
        exit 2
      fi
      shift 2
      ;;
    *)
      echo "usage: $0 [xcb|offscreen] [--out <file>]" >&2
      exit 2
      ;;
  esac
done

TMP_OUT=$(mktemp)
XVFB_PID=""
APP_CONTAINER="lt-qt-spike-measure-$$"

cleanup() {
  if [[ -n "$XVFB_PID" ]]; then
    kill "$XVFB_PID" 2>/dev/null || true
    wait "$XVFB_PID" 2>/dev/null || true
  fi
  podman rm -f "$APP_CONTAINER" >/dev/null 2>&1 || true
  rm -f "$TMP_OUT"
}
trap cleanup EXIT

DISPLAY_ENV=""
if [[ "$PLATFORM" == "xcb" ]]; then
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
  DISPLAY_ENV=":98"
fi

export CONTAINER_NAME="$APP_CONTAINER"
if [[ -n "$DISPLAY_ENV" ]]; then
  export DISPLAY="$DISPLAY_ENV"
else
  unset DISPLAY || true
fi
export QT_QPA_PLATFORM="$PLATFORM"

"$HERE/run.sh" bash -c '
set -euo pipefail
cd spike/qt-widgets
./bin/qt-spike >/tmp/qt-spike-measure.log 2>&1 &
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
' > "$TMP_OUT" 2>&1

cat "$TMP_OUT"
echo "--- summary"

SUMMARY=$(python3 - "$TMP_OUT" "$PLATFORM" <<'PY'
import re, statistics, sys
path, platform = sys.argv[1], sys.argv[2]
samples = []
for line in open(path):
    m = re.match(r"SAMPLE t=(\d+) PSS_KB=(\d+) RSS_KB=(\d+)", line.strip())
    if m:
        samples.append((int(m.group(1)), int(m.group(2)), int(m.group(3))))
if len(samples) < 3:
    sys.exit(f"not enough samples: {samples}")
last = samples[-3:]
pss_mb = statistics.median(x[1] for x in last) / 1024.0
rss_mb = statistics.median(x[2] for x in last) / 1024.0
print(f"PLATFORM={platform} PSS_MB={pss_mb:.1f} RSS_MB={rss_mb:.1f}")
PY
)
echo "$SUMMARY"
if [[ -n "$OUT_FILE" ]]; then
  {
    cat "$TMP_OUT"
    echo "--- summary"
    echo "$SUMMARY"
  } > "$OUT_FILE"
fi
