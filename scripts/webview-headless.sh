#!/usr/bin/env bash
# 在无头 Mutter（Wayland + Xwayland + 虚拟显示器）或 Xvfb 里运行一条 GUI 命令。
#
# 用途:从 SSH / CI 会话启动 webview 并做自动化（点击、截图），不依赖已登录的
# 物理桌面。Mutter 走 GPU render node（/dev/dri/renderD*）合成，比 Xvfb 更接近
# 真实 Wayland 桌面；Xwayland 提供 :0（或 :N）给 xdotool / x11grab 使用。
# 没有 GPU / Mutter 起不来时退到 Xvfb（软件渲染，只适合做趋势对比）。
#
# 用法:
#   scripts/webview-headless.sh [--display auto|mutter|xvfb] [--size WxH] [--state-dir DIR] -- <command...>
#   scripts/webview-headless.sh -- just go-dev-webview
#
# 产物:
#   $STATE_DIR/display.env   DISPLAY / WAYLAND_DISPLAY / XAUTHORITY / XDG_RUNTIME_DIR /
#                            GDK_BACKEND / LT_HEADLESS_DISPLAY_KIND（mutter|xvfb）
#   $STATE_DIR/mutter.log    Mutter 日志
#   $STATE_DIR/xvfb.log      Xvfb 日志（仅 xvfb 路径）
#   $STATE_DIR/data|config   隔离的 keyring 与应用配置（默认不复用真实桌面数据）
#
# 依赖: mutter、Xwayland、Xvfb、dbus-run-session；应用需要 Secret Service 时还要
#       gnome-keyring-daemon。WebKit 启动崩溃时可 export WEBKIT_DISABLE_DMABUF_RENDERER=1。
set -euo pipefail

usage() {
    cat <<'EOF'
用法: webview-headless.sh [选项] -- <command...>

  --display HOW    auto（默认，先 mutter，约 6 秒内没就绪就回退 Xvfb）
                   | mutter | xvfb
  --size WxH       虚拟显示器尺寸，默认 1280x800
  --state-dir DIR  运行时/keyring/应用配置目录，默认 $TMPDIR/little-timer-headless
  -h, --help       显示本帮助

环境变量:
  LT_HEADLESS_STATE_DIR          同 --state-dir
  LT_HEADLESS_KEYRING_PASSWORD   测试 keyring 口令，默认 little-timer-headless
  LT_HEADLESS_GDK_BACKEND        默认 x11（Xwayland，xdotool 可用）；设 wayland 用原生 Wayland
  LT_HEADLESS_A11Y=1             不设 NO_AT_BRIDGE，保留 AT-SPI（可做无障碍自动化）
EOF
}

SIZE=1280x800
DISPLAY_KIND=auto
STATE_DIR="${LT_HEADLESS_STATE_DIR:-${TMPDIR:-/tmp}/little-timer-headless}"
while [[ $# -gt 0 ]]; do
    case "$1" in
        --display)
            DISPLAY_KIND="${2:-}"
            case "$DISPLAY_KIND" in
                auto|mutter|xvfb) ;;
                *)
                    echo "--display 只接受 auto|mutter|xvfb" >&2
                    exit 2
                    ;;
            esac
            shift 2
            ;;
        --size)
            SIZE="${2:-}"
            [[ "$SIZE" =~ ^[0-9]+x[0-9]+$ ]] || { echo "--size 需要 WxH" >&2; exit 2; }
            shift 2
            ;;
        --state-dir)
            STATE_DIR="${2:-}"
            [[ -n "$STATE_DIR" ]] || { echo "--state-dir 需要目录" >&2; exit 2; }
            shift 2
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        --)
            shift
            break
            ;;
        -*)
            usage >&2
            exit 2
            ;;
        *)
            break
            ;;
    esac
done
if [[ $# -eq 0 ]]; then
    usage >&2
    exit 2
fi

need_bin() {
    command -v "$1" >/dev/null 2>&1 || {
        echo "缺少 $1。Fedora: sudo dnf install mutter xorg-x11-server-Xwayland xorg-x11-server-Xvfb; Debian/Ubuntu: sudo apt install mutter xwayland xvfb" >&2
        exit 1
    }
}
need_bin dbus-run-session
case "$DISPLAY_KIND" in
    mutter)
        need_bin mutter
        need_bin Xwayland
        ;;
    xvfb)
        need_bin Xvfb
        ;;
    auto)
        need_bin mutter
        need_bin Xwayland
        need_bin Xvfb
        ;;
esac

RUNTIME_DIR="$STATE_DIR/runtime"
mkdir -p "$RUNTIME_DIR" "$STATE_DIR/data" "$STATE_DIR/config"
chmod 700 "$RUNTIME_DIR"

# 同一个 state-dir 只允许一个实例，避免抢 wayland-0 / X display。
if command -v flock >/dev/null 2>&1; then
    exec 9>"$STATE_DIR/lock"
    flock -n 9 || { echo "另一个 webview-headless 正在使用 $STATE_DIR" >&2; exit 1; }
fi

# 上次异常退出留下的 socket/auth 会挡住本次启动；锁已保证没有活实例。
rm -f "$RUNTIME_DIR/wayland-0" "$RUNTIME_DIR/wayland-0.lock" \
      "$RUNTIME_DIR"/.mutter-Xwaylandauth.* 2>/dev/null || true

# 隔离 keyring 与应用配置；HOME / GOCACHE 保持调用者的，避免 go/pnpm 缓存失效。
# Go 的 env 文件（go env -w 的 GOPROXY/GOFLAGS 等）也保留，否则 XDG_CONFIG_HOME
# 隔离会让这些设置失效。
if [ -z "${GOENV:-}" ] && [ -n "${HOME:-}" ] && [ -f "$HOME/.config/go/env" ]; then
    export GOENV="$HOME/.config/go/env"
fi
export XDG_RUNTIME_DIR="$RUNTIME_DIR"
export XDG_DATA_HOME="$STATE_DIR/data"
export XDG_CONFIG_HOME="$STATE_DIR/config"
export LT_HEADLESS_SIZE="$SIZE"
export LT_HEADLESS_STATE="$STATE_DIR"
export LT_HEADLESS_MUTTER_LOG="$STATE_DIR/mutter.log"
export LT_HEADLESS_XVFB_LOG="$STATE_DIR/xvfb.log"
export LT_HEADLESS_REQUESTED_DISPLAY="$DISPLAY_KIND"

dbus-run-session -- bash -c '
    set -euo pipefail
    : "${XDG_RUNTIME_DIR:?}"

    COMP_PID=""
    READY_KIND=""

    cleanup() {
        if [ -n "$COMP_PID" ]; then
            kill "$COMP_PID" 2>/dev/null || true
            wait "$COMP_PID" 2>/dev/null || true
            COMP_PID=""
        fi
    }
    trap cleanup EXIT INT TERM

    start_mutter() {
        mutter --headless --wayland --wayland-display=wayland-0 \
            --virtual-monitor "$LT_HEADLESS_SIZE" >"$LT_HEADLESS_MUTTER_LOG" 2>&1 &
        COMP_PID=$!

        for _ in $(seq 1 60); do
            [ -S "$XDG_RUNTIME_DIR/wayland-0" ] && break
            sleep 0.1
        done
        if [ ! -S "$XDG_RUNTIME_DIR/wayland-0" ]; then
            echo "mutter 没有起来，日志:" >&2
            tail -20 "$LT_HEADLESS_MUTTER_LOG" >&2 || true
            cleanup
            return 1
        fi

        # Xwayland 的显示号由 mutter 决定（:0 被占时会用 :1），从日志里读实际值。
        local disp=""
        for _ in $(seq 1 60); do
            disp=$(sed -n "s/.*Using public X11 display \(:[0-9][0-9]*\).*/\1/p" "$LT_HEADLESS_MUTTER_LOG" 2>/dev/null | head -1)
            [ -n "$disp" ] && break
            sleep 0.1
        done
        if [ -z "$disp" ]; then
            echo "Xwayland 没有起来，日志:" >&2
            tail -20 "$LT_HEADLESS_MUTTER_LOG" >&2 || true
            cleanup
            return 1
        fi

        export WAYLAND_DISPLAY=wayland-0
        export DISPLAY="$disp"
        XAUTHORITY=$(ls -t "$XDG_RUNTIME_DIR"/.mutter-Xwaylandauth.* 2>/dev/null | head -1 || true)
        if [ -z "$XAUTHORITY" ]; then
            echo "找不到 Xwayland 的 XAUTHORITY 文件" >&2
            cleanup
            return 1
        fi
        export XAUTHORITY
        READY_KIND=mutter
    }

    # 找空闲 display（:90 起；:99 常被系统级 Xvfb 占着），用 xdotool 探测就绪。
    start_xvfb() {
        unset WAYLAND_DISPLAY XAUTHORITY
        local n candidate
        for n in $(seq 90 120); do
            candidate=":$n"
            [ -e "/tmp/.X11-unix/X$n" ] && continue
            [ -e "/tmp/.X$n-lock" ] && continue
            Xvfb "$candidate" -screen 0 "${LT_HEADLESS_SIZE}x24" -nolisten tcp \
                >"$LT_HEADLESS_XVFB_LOG" 2>&1 &
            COMP_PID=$!
            for _ in $(seq 1 100); do
                if DISPLAY="$candidate" xdotool getdisplaygeometry >/dev/null 2>&1; then
                    DISPLAY="$candidate"
                    export DISPLAY
                    READY_KIND=xvfb
                    return 0
                fi
                sleep 0.1
            done
            echo "Xvfb $candidate 没起来，换下一个" >&2
            cleanup
        done
        echo "找不到空闲 display 或 Xvfb 起不来" >&2
        tail -20 "$LT_HEADLESS_XVFB_LOG" >&2 || true
        return 1
    }

    case "$LT_HEADLESS_REQUESTED_DISPLAY" in
        mutter)
            start_mutter || exit 1
            ;;
        xvfb)
            start_xvfb || exit 1
            ;;
        auto)
            if ! start_mutter; then
                echo "mutter 未就绪，回退 Xvfb（软件渲染）" >&2
                start_xvfb || exit 1
            fi
            ;;
    esac

    # Xvfb 没有可用的 dmabuf/EGL 路径，WebKitGTK 在 webview_navigate 里会偶发
    # SIGABRT（CI 上稳定复现过）。默认关掉 dmabuf，改走共享内存；需要覆盖时显式 export。
    if [ "$READY_KIND" = xvfb ]; then
        export WEBKIT_DISABLE_DMABUF_RENDERER="${WEBKIT_DISABLE_DMABUF_RENDERER:-1}"
    fi

    # 默认让 GTK 走 X11：xdotool / x11grab 才能找到窗口。需要原生 Wayland
    # 时设 LT_HEADLESS_GDK_BACKEND=wayland（输入注入需 portal 或 ydotool）。
    export GDK_BACKEND="${LT_HEADLESS_GDK_BACKEND:-x11}"

    if command -v xdotool >/dev/null 2>&1; then
        for _ in $(seq 1 50); do
            xdotool getdisplaygeometry >/dev/null 2>&1 && break
            sleep 0.1
        done
    fi

    # 应用启动即要求 Secret Service；在私有会话总线上建一个测试 keyring。
    # 真实桌面的 keyring 口令未知，所以默认隔离 XDG_DATA_HOME，不复用。
    if command -v gnome-keyring-daemon >/dev/null 2>&1; then
        printf "%s" "${LT_HEADLESS_KEYRING_PASSWORD:-little-timer-headless}" |
            gnome-keyring-daemon --unlock --components=secrets --daemonize >/dev/null 2>&1 || true
    else
        echo "warning: 没有 gnome-keyring-daemon；需要 Secret Service 的应用会启动失败" >&2
    fi

    # 无头会话里 at-spi 激活偶尔会拖垮 GTK/WebKit 启动；需要 AT-SPI 自动化时设
    # LT_HEADLESS_A11Y=1 保留它。
    if [ "${LT_HEADLESS_A11Y:-0}" != "1" ]; then
        export NO_AT_BRIDGE=1
    fi

    {
        printf "export XDG_RUNTIME_DIR=%q\n" "$XDG_RUNTIME_DIR"
        if [ -n "${WAYLAND_DISPLAY:-}" ]; then
            printf "export WAYLAND_DISPLAY=%q\n" "$WAYLAND_DISPLAY"
        fi
        printf "export DISPLAY=%q\n" "$DISPLAY"
        if [ -n "${XAUTHORITY:-}" ]; then
            printf "export XAUTHORITY=%q\n" "$XAUTHORITY"
        fi
        printf "export GDK_BACKEND=%q\n" "$GDK_BACKEND"
        if [ -n "${WEBKIT_DISABLE_DMABUF_RENDERER:-}" ]; then
            printf "export WEBKIT_DISABLE_DMABUF_RENDERER=%q\n" "$WEBKIT_DISABLE_DMABUF_RENDERER"
        fi
        printf "export LT_HEADLESS_DISPLAY_KIND=%q\n" "$READY_KIND"
    } > "$LT_HEADLESS_STATE/display.env"
    echo "headless display ready: kind=$READY_KIND DISPLAY=$DISPLAY${WAYLAND_DISPLAY:+ WAYLAND_DISPLAY=$WAYLAND_DISPLAY}"
    echo "另一个 shell: source $LT_HEADLESS_STATE/display.env  # 然后 xdotool / ffmpeg -window_id"

    "$@"
' headless "$@"
