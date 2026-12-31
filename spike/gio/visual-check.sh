#!/usr/bin/env bash
# Start the Gio spike window under Xvfb, screenshot, click the start button,
# screenshot again. Same idea as spike/qt-widgets/visual-check.sh.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
OUT_DIR=${1:-/mnt/cache/tmp/opencode/gio-spike}
DISPLAY_NUM=${DISPLAY_NUM:-98}
CONTAINER_NAME="lt-gio-spike-visual-$$"
CLICK_X=${CLICK_X:-0}   # 0 => compute from the window geometry
CLICK_Y=${CLICK_Y:-0}

mkdir -p "$OUT_DIR"
rm -f "$OUT_DIR/shot-before.png" "$OUT_DIR/shot-after.png"

cleanup() {
  podman rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
  if [[ -n "${APP_PID:-}" ]]; then
    kill "$APP_PID" >/dev/null 2>&1 || true
    wait "$APP_PID" >/dev/null 2>&1 || true
  fi
  if [[ -n "${XVFB_PID:-}" ]]; then
    kill "$XVFB_PID" >/dev/null 2>&1 || true
    wait "$XVFB_PID" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

if [[ -S "/tmp/.X11-unix/X${DISPLAY_NUM}" ]]; then
  echo "error: display :${DISPLAY_NUM} is already in use" >&2
  exit 1
fi

Xvfb ":${DISPLAY_NUM}" -screen 0 1280x800x24 -ac >"$OUT_DIR/xvfb.log" 2>&1 &
XVFB_PID=$!
for _ in $(seq 1 50); do
  [[ -S "/tmp/.X11-unix/X${DISPLAY_NUM}" ]] && break
  sleep 0.1
done
if [[ ! -S "/tmp/.X11-unix/X${DISPLAY_NUM}" ]]; then
  echo "error: Xvfb failed to start on :${DISPLAY_NUM}" >&2
  cat "$OUT_DIR/xvfb.log" >&2 || true
  exit 1
fi

export CONTAINER_NAME
DISPLAY=":${DISPLAY_NUM}" "$ROOT/spike/gio/run.sh" \
  bash -c 'cd spike/gio && exec ./bin/gio-spike' \
  >"$OUT_DIR/app.log" 2>&1 &
APP_PID=$!

WID=""
for _ in $(seq 1 100); do
  WID=$(DISPLAY=":${DISPLAY_NUM}" xdotool search --name "Little Timer" 2>/dev/null | head -n 1 || true)
  [[ -n "$WID" ]] && break
  sleep 0.2
done
if [[ -z "$WID" ]]; then
  echo "error: window 'Little Timer' not found" >&2
  cat "$OUT_DIR/app.log" >&2 || true
  exit 1
fi

sleep 1
ffmpeg -loglevel error -f x11grab -draw_mouse 0 -video_size 1280x800 \
  -i ":${DISPLAY_NUM}" -frames:v 1 -y "$OUT_DIR/shot-before.png"

eval "$(DISPLAY=":${DISPLAY_NUM}" xdotool getwindowgeometry --shell "$WID")"
if [[ "$CLICK_X" == "0" ]]; then
  # measured from probe.png: the full-width material button spans y 124..156
  CLICK_X=$((X + 400))
  CLICK_Y=$((Y + 140))
fi
DISPLAY=":${DISPLAY_NUM}" xdotool mousemove --sync "$CLICK_X" "$CLICK_Y" click 1
sleep 0.8
ffmpeg -loglevel error -f x11grab -draw_mouse 0 -video_size 1280x800 \
  -i ":${DISPLAY_NUM}" -frames:v 1 -y "$OUT_DIR/shot-after.png"

echo "visual-check ok: $OUT_DIR/shot-before.png $OUT_DIR/shot-after.png (window ${WIDTH}x${HEIGHT}+${X}+${Y}, click at ${CLICK_X},${CLICK_Y})"
