#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
IMAGE=${IMAGE:-localhost/lt-gio-dev:bookworm}

GOROOT="$(readlink -f "$(go env GOROOT)")"
GOMODCACHE="$(readlink -f "$(go env GOMODCACHE)")"
GOCACHE="$(readlink -f "$(go env GOCACHE)")"

args=(
  --rm
  --security-opt label=disable
  -v "$GOROOT:/opt/go:ro"
  -v "$GOMODCACHE:$GOMODCACHE"
  -v "$GOCACHE:$GOCACHE"
  -v "$ROOT:$ROOT"
  -v /tmp/.X11-unix:/tmp/.X11-unix
  -w "$ROOT"
  -e "GOROOT=/opt/go"
  -e "GOMODCACHE=$GOMODCACHE"
  -e "GOCACHE=$GOCACHE"
  -e "PATH=/opt/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
  -e GOPROXY=https://goproxy.cn,direct
  -e CGO_ENABLED=1
  -e GOTOOLCHAIN=local
  # Xvfb has no GPU: force Mesa's llvmpipe software rasterizer.
  -e LIBGL_ALWAYS_SOFTWARE=1
)

if [[ -n "${CONTAINER_NAME:-}" ]]; then
  args+=(--name "$CONTAINER_NAME")
fi
if [[ -n "${DISPLAY:-}" ]]; then
  args+=(-e "DISPLAY=$DISPLAY")
fi
if [[ -n "${GALLIUM_DRIVER:-}" ]]; then
  args+=(-e "GALLIUM_DRIVER=$GALLIUM_DRIVER")
fi

exec podman run "${args[@]}" "$IMAGE" "$@"
