#!/usr/bin/env bash
# 在无头 Mutter / Xvfb 里跑固定的 webview 场景，采集 PSS/USS/RSS/CPU/线程。
#
# 用法:
#   scripts/measure-webview-memory.sh [--binary PATH] [--out DIR] \
#       [--scenario smoke|soak|floor] [--display auto|mutter|xvfb] \
#       [--wallpaper PATH] [--app-url URL]
#
# 产物（默认 perf-out/memory-<时间戳>/）:
#   samples.csv  metrics.json  screenshots/  app.log  display.env
#
# 前提: 已用 `just webview-build` 构建出核心（server-webview，-tags "webview,embed_ui"）
# 与同目录的窗口二进制（little-timer-ui，-tags "webview"）；本机 8080 空闲
# （embedded URL 固定 8080）。数字只在同一 environment
# （display/build/webkit/runner/wallpaper/carrier）之间比较。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BINARY="$ROOT/neo-src/bin/server-webview"
OUT=""
SCENARIO=smoke
DISPLAY_KIND=auto
PORT=8080
WALLPAPER=""
WALLPAPER_NAME=""
WALLPAPER_SERVED=""
APP_URL=""

usage() {
    cat <<'EOF'
用法: measure-webview-memory.sh [选项]

  --binary PATH             默认 neo-src/bin/server-webview
  --out DIR                 默认 perf-out/memory-<时间戳>
  --scenario smoke|soak|floor
                            默认 smoke（soak 用于发布前 10 分钟斜率；
                            floor 只加载空白页，量 WebKit 引擎地板）
  --display auto|mutter|xvfb
  --wallpaper PATH          floor 场景的背景图（只允许配 --scenario floor）。
                            图片会被拷进临时 http 目录，floor 页用
                            background-image + background-size: cover 铺满
  --app-url URL             app 场景要加载的页面（只允许配 --scenario smoke|soak）。
                            默认 http://127.0.0.1:$PORT/?runtime=webview，
                            与 embed 二进制的 defaultAppURL 一致；用于归因实验
                            （例如加 query 打开前端的临时开关）。
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --binary) BINARY="${2:?}"; shift 2 ;;
        --out) OUT="${2:?}"; shift 2 ;;
        --scenario) SCENARIO="${2:?}"; shift 2 ;;
        --display) DISPLAY_KIND="${2:?}"; shift 2 ;;
        --wallpaper) WALLPAPER="${2:?}"; shift 2 ;;
        --app-url) APP_URL="${2:?--app-url 需要 URL}"; shift 2 ;;
        -h|--help) usage; exit 0 ;;
        *) usage >&2; exit 2 ;;
    esac
done

case "$SCENARIO" in
    smoke|soak|floor) ;;
    *) echo "--scenario 只接受 smoke|soak|floor" >&2; exit 2 ;;
esac
case "$DISPLAY_KIND" in
    auto|mutter|xvfb) ;;
    *) echo "--display 只接受 auto|mutter|xvfb" >&2; exit 2 ;;
esac
# floor 载体重载：只认 http|data|空。别的值（如手误 htp）必须报错，
# 否则会静默退回 data，把「同载体对照」变成不可比的跨载体对照。
case "${LT_FLOOR_CARRIER:-}" in
    ""|http|data) ;;
    *) echo "LT_FLOOR_CARRIER 只接受 http|data|空（实得: ${LT_FLOOR_CARRIER}）" >&2; exit 2 ;;
esac
if [[ -n "$WALLPAPER" && "$SCENARIO" != floor ]]; then
    echo "--wallpaper 只能配 --scenario floor" >&2
    exit 2
fi
if [[ -n "$APP_URL" && "$SCENARIO" == floor ]]; then
    echo "--app-url 只能配 app 场景（smoke|soak）" >&2
    exit 2
fi
if [[ -n "$APP_URL" && "$APP_URL" != http://* && "$APP_URL" != https://* ]]; then
    echo "--app-url 需要 http:// 或 https:// 开头的 URL: $APP_URL" >&2
    exit 2
fi
if [[ -z "$APP_URL" ]]; then
    # 与 neo-src/internal/webview/url_embed.go 的 defaultAppURL 保持一致。
    APP_URL="http://127.0.0.1:$PORT/?runtime=webview"
fi
if [[ -n "$WALLPAPER" ]]; then
    [[ -f "$WALLPAPER" ]] || { echo "找不到壁纸: $WALLPAPER" >&2; exit 1; }
    WALLPAPER="$(cd "$(dirname "$WALLPAPER")" && pwd)/$(basename "$WALLPAPER")"
    WALLPAPER_NAME="$(basename "$WALLPAPER")"
    WALLPAPER_EXT="${WALLPAPER_NAME##*.}"
    if [[ "$WALLPAPER_EXT" == "$WALLPAPER_NAME" || -z "$WALLPAPER_EXT" ]]; then
        echo "--wallpaper 需要带扩展名的图片文件: $WALLPAPER_NAME" >&2
        exit 1
    fi
    # 扩展名会拼进 CSS url('wallpaper.<ext>')，只允许字母数字。带引号/空格
    # 的扩展名（如 photo.jp'g）会让整条声明失效、壁纸静默不加载。
    if [[ ! "$WALLPAPER_EXT" =~ ^[A-Za-z0-9]+$ ]]; then
        echo "--wallpaper 扩展名只允许字母数字（实得: '$WALLPAPER_EXT'）: $WALLPAPER_NAME" >&2
        exit 1
    fi
    # 必须是后端认可的图片扩展名。只查"字母数字"不够：wallpaper.txt /
    # wallpaper.html 也能 200，但浏览器解不出图 → 壁纸没渲染，这一轮却会
    # 被记成"带壁纸"数据点（假数据）。列表对齐
    # neo-src/internal/http/handlers/wallpaper_image.go 的 processWallpaperImage。
    WALLPAPER_EXT_LC="${WALLPAPER_EXT,,}"
    case "$WALLPAPER_EXT_LC" in
        jpg|jpeg|png|webp|gif|svg|bmp) ;;
        *)
            echo "--wallpaper 只支持图片扩展名 jpg/jpeg/png/webp/gif/svg/bmp（实得: '$WALLPAPER_EXT'）: $WALLPAPER_NAME" >&2
            exit 1
            ;;
    esac
    # http 目录里用固定文件名，避免壁纸文件名里的引号/空格破坏 CSS url()。
    WALLPAPER_SERVED="wallpaper.$WALLPAPER_EXT"
fi

for bin in curl python3 xdotool ffmpeg; do
    command -v "$bin" >/dev/null 2>&1 || { echo "缺少 $bin" >&2; exit 1; }
done
[[ -x "$BINARY" ]] || { echo "找不到可执行文件: $BINARY（先跑 just webview-build）" >&2; exit 1; }
if (exec 3<>"/dev/tcp/127.0.0.1/$PORT") 2>/dev/null; then
    exec 3>&- 3<&-
    echo "127.0.0.1:$PORT 已被占用；embed webview 的 URL 固定 8080，先腾出来" >&2
    exit 1
fi

if [[ -z "$OUT" ]]; then
    OUT="$ROOT/perf-out/memory-$(date +%Y%m%d-%H%M%S)"
fi
mkdir -p "$OUT/screenshots"
OUT="$(cd "$OUT" && pwd)"
STATE="$OUT/state"
mkdir -p "$STATE/db" "$STATE/data" "$STATE/config"
SAMPLES="$OUT/samples.csv"
echo "ts,phase,process,pid,pss_kb,uss_kb,rss_kb,cpu_ticks,threads" > "$SAMPLES"

APP_LOG="$OUT/app.log"
HEADLESS_PID=""
APP_PID=""
WIN_ID=""
START_MS=$(date +%s%3N)
TIME_TO_READY_MS=""
PAGE=app
FLOOR_URL=""
FLOOR_SERVER_PID=""
FLOOR_DIR=""
FLOOR_CARRIER=""

cleanup() {
    set +e
    if [[ -n "$APP_PID" ]] && kill -0 "$APP_PID" 2>/dev/null; then
        kill "$APP_PID" 2>/dev/null
    fi
    pkill -f "db-path $STATE/db/little-timer.db" 2>/dev/null
    if [[ -n "$HEADLESS_PID" ]] && kill -0 "$HEADLESS_PID" 2>/dev/null; then
        kill "$HEADLESS_PID" 2>/dev/null
        wait "$HEADLESS_PID" 2>/dev/null
    fi
    if [[ -n "$FLOOR_SERVER_PID" ]] && kill -0 "$FLOOR_SERVER_PID" 2>/dev/null; then
        kill "$FLOOR_SERVER_PID" 2>/dev/null
        wait "$FLOOR_SERVER_PID" 2>/dev/null
    fi
    [[ -n "$FLOOR_DIR" ]] && rm -rf "$FLOOR_DIR"
}
trap cleanup EXIT INT TERM

# ---- floor 场景：窗口只加载空白页，量 WebKit 引擎地板 ----
# 默认用内联 data: URL（webview_go 文档明确支持 data:text/html 导航）；
# 若某个 WebKitGTK 版本拒绝 data: 顶层导航，启动失败后自动回退到本地
# http.server 承载同一张 floor 页（临时目录随脚本退出清理）。
# 带壁纸时必须走 http：图片是独立资源，data: URL 引用不到它。
floor_page_html() { # floor 页 HTML；壁纸存在时铺成整屏背景
    local css='html,body{height:100%;margin:0;background:#000;color:#fff}'
    if [[ -n "$WALLPAPER_SERVED" ]]; then
        css="html,body{height:100%;margin:0;background:#000;color:#fff}body{background-image:url('$WALLPAPER_SERVED');background-size:cover;background-position:center;background-repeat:no-repeat}"
    fi
    printf '<!doctype html><style>%s</style><h1>LT-FLOOR</h1>\n' "$css"
}

# 自证壁纸真的被加载：python http.server 的访问日志会记下浏览器对
# wallpaper.<ext> 的 GET。抓到一条 200 就说明 CSS 引用有效且资源可读；
# 抓不到就不能产出「带壁纸」数据点（否则等于把没加载的图当成有加载）。
# 日志行形如：127.0.0.1 - - [10/Dec/2026 08:00:00] "GET /wallpaper.jpg HTTP/1.1" 200 -
wallpaper_was_requested() { # logfile served_name → 0 表示有成功的 200 请求
    local log=$1 name=$2
    [[ -f "$log" ]] || return 1
    grep -Eq "\"GET /${name//./\\.} HTTP/[0-9.]+\" 200 " "$log"
}

floor_data_url() {
    local html
    html=$(floor_page_html)
    html=${html//#/%23}
    printf 'data:text/html,%s' "$html"
}

pick_free_port() {
    python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}

start_floor_http_server() {
    if [[ -n "$FLOOR_SERVER_PID" ]] && kill -0 "$FLOOR_SERVER_PID" 2>/dev/null; then
        return 0
    fi
    local port
    port=$(pick_free_port)
    [[ -n "$FLOOR_DIR" ]] && rm -rf "$FLOOR_DIR"
    FLOOR_DIR=$(mktemp -d)
    if [[ -n "$WALLPAPER" ]]; then
        cp "$WALLPAPER" "$FLOOR_DIR/$WALLPAPER_SERVED"
    fi
    floor_page_html > "$FLOOR_DIR/floor.html"
    python3 -m http.server "$port" --bind 127.0.0.1 -d "$FLOOR_DIR" >"$OUT/floor-http.log" 2>&1 &
    FLOOR_SERVER_PID=$!
    for _ in $(seq 1 50); do
        curl -sf "http://127.0.0.1:$port/floor.html" >/dev/null 2>&1 && break
        sleep 0.1
    done
    curl -sf "http://127.0.0.1:$port/floor.html" >/dev/null || return 1
    FLOOR_URL="http://127.0.0.1:$port/floor.html"
}

if [[ "$SCENARIO" == floor ]]; then
    PAGE=floor
    # LT_FLOOR_CARRIER=http 强制 floor 页走本地 http（默认 data: URL）。
    # 壁纸版本来就必须走 http；要量「一张壁纸的边际成本」，两侧都用 http 载体。
    if [[ -n "$WALLPAPER" || "${LT_FLOOR_CARRIER:-auto}" == http ]]; then
        start_floor_http_server || { echo "floor 页的本地 http 服务启动失败" >&2; exit 1; }
        FLOOR_CARRIER=http
    else
        FLOOR_URL=$(floor_data_url)
        FLOOR_CARRIER=data
    fi
fi

stop_app() {
    set +e
    if [[ -n "$APP_PID" ]] && kill -0 "$APP_PID" 2>/dev/null; then
        kill "$APP_PID" 2>/dev/null
    fi
    pkill -f "db-path $STATE/db/little-timer.db" 2>/dev/null
    if [[ -n "$HEADLESS_PID" ]] && kill -0 "$HEADLESS_PID" 2>/dev/null; then
        kill "$HEADLESS_PID" 2>/dev/null
        wait "$HEADLESS_PID" 2>/dev/null
    fi
    HEADLESS_PID=""
    APP_PID=""
    set -e
}

# 启动一次；成功返回 0，失败返回 1（WebKitGTK 在无头 X 下偶发 SIGABRT，
# 见计划 Task 3 的已知问题；调用方负责重试）。
boot_app() {
    echo "== 启动无头 webview（$DISPLAY_KIND，state=$STATE）"
    rm -f "$STATE/display.env"
    # floor 场景加载空白页；app 场景加载 --app-url（默认等同生产 URL）。
    local webview_url
    if [[ "$SCENARIO" == floor ]]; then
        webview_url="$FLOOR_URL"
    else
        webview_url="$APP_URL"
    fi
    echo "webview URL: $webview_url"
    LT_HEADLESS_STATE_DIR="$STATE" \
        LT_WEBVIEW_URL="$webview_url" \
        "$ROOT/scripts/webview-headless.sh" --display "$DISPLAY_KIND" --state-dir "$STATE" -- \
        "$BINARY" serve --webview --port "$PORT" --db-path "$STATE/db/little-timer.db" \
        >"$APP_LOG" 2>&1 &
    HEADLESS_PID=$!

    for _ in $(seq 1 200); do
        [[ -f "$STATE/display.env" ]] && break
        kill -0 "$HEADLESS_PID" 2>/dev/null || return 1
        sleep 0.1
    done
    [[ -f "$STATE/display.env" ]] || return 1
    # shellcheck disable=SC1090
    source "$STATE/display.env"
    cp "$STATE/display.env" "$OUT/display.env"
    KIND="${LT_HEADLESS_DISPLAY_KIND:-unknown}"

    for _ in $(seq 1 300); do
        curl -sf "http://127.0.0.1:$PORT/api/state" >/dev/null 2>&1 && break
        sleep 0.2
    done
    curl -sf "http://127.0.0.1:$PORT/api/state" >/dev/null || return 1

    # 只认可执行文件本身：pgrep -f 也会匹配到 headless 包装脚本（它的命令行里
    # 带着被启动的 server-webview 参数），上一次运行残留的包装脚本还会拿到更小的
    # pid。取最后一个匹配（即本次启动的进程），避免把采样挂到已死的旧进程上。
    APP_PID=""
    for pid in $(pgrep -f "server-webview serve --webview --port $PORT" 2>/dev/null || true); do
        if [[ "$(basename "$(readlink "/proc/$pid/exe" 2>/dev/null || true)")" == "server-webview" ]]; then
            APP_PID=$pid
        fi
    done
    [[ -n "$APP_PID" ]] || return 1

    # GTK 会先建几个 1x1 / 200x200 的辅助窗口，同名搜索会先命中它们；
    # 取面积最大的那个才是真正的主窗口（800x600）。
    WIN_ID=""
    for _ in $(seq 1 100); do
        WIN_ID=""
        best_area=0
        for id in $(xdotool search --name "Little" 2>/dev/null || true); do
            WIDTH=0; HEIGHT=0; X=0; Y=0
            eval "$(xdotool getwindowgeometry --shell "$id" 2>/dev/null || true)"
            area=$(( WIDTH * HEIGHT ))
            if (( area > best_area )); then
                best_area=$area
                WIN_ID=$id
                WIN_X="${X:-0}"; WIN_Y="${Y:-0}"; WIN_W="${WIDTH:-800}"; WIN_H="${HEIGHT:-600}"
            fi
        done
        if [[ -n "$WIN_ID" ]] && (( best_area >= 400 * 300 )); then
            break
        fi
        sleep 0.2
    done
    [[ -n "$WIN_ID" ]] || return 1
    # 首次拿到主窗口即视为「就绪」：从脚本启动到窗口出现的墙钟时间。
    if [[ -z "$TIME_TO_READY_MS" ]]; then
        TIME_TO_READY_MS=$(( $(date +%s%3N) - START_MS ))
    fi
    echo "窗口 $WIN_W x $WIN_H @ $WIN_X,$WIN_Y（time_to_ready ${TIME_TO_READY_MS}ms）"
    return 0
}

boot_with_retries() {
    local boot_attempts="${LT_BOOT_ATTEMPTS:-3}"
    local attempt
    for attempt in $(seq 1 "$boot_attempts"); do
        if boot_app; then
            return 0
        fi
        echo "启动失败（第 $attempt/$boot_attempts 次），日志尾部:" >&2
        tail -20 "$APP_LOG" >&2 || true
        stop_app
        rm -rf "$STATE/db" "$STATE/runtime" 2>/dev/null || true
        sleep 2
    done
    echo "webview 连续 $boot_attempts 次启动失败" >&2
    return 1
}

if ! boot_with_retries; then
    if [[ "$SCENARIO" == floor && "$FLOOR_CARRIER" == data ]]; then
        # data: 顶层导航不被接受时的兜底：本地静态服务同一张 floor 页。
        echo "floor 页 data: URL 启动失败，回退到本地 http.server" >&2
        if start_floor_http_server; then
            FLOOR_CARRIER=http
            if boot_with_retries; then
                :
            else
                echo "floor 页（data: 与 http 两种方式）都无法启动" >&2
                exit 1
            fi
        else
            echo "floor 页（data: 与 http 两种方式）都无法启动" >&2
            exit 1
        fi
    else
        exit 1
    fi
fi

# 800x600 布局坐标 → 实际窗口坐标
click() {
    local rx=$1 ry=$2
    xdotool mousemove $((WIN_X + rx * WIN_W / 800)) $((WIN_Y + ry * WIN_H / 600)) click 1
    sleep 0.6
}

shot() {
    local name=$1
    ffmpeg -loglevel error -f x11grab -video_size "${WIN_W}x${WIN_H}" \
        -i "$DISPLAY+$WIN_X,$WIN_Y" -frames:v 1 -y "$OUT/screenshots/$name.png" 2>/dev/null || true
}

api_get() { curl -sf "http://127.0.0.1:$PORT$1"; }

post_json() {
    curl -sf -X POST "http://127.0.0.1:$PORT$1" -H 'Content-Type: application/json' -d "$2"
}

# ---- seed：一个习惯集 + 一个习惯（mutation 必须带 version，乐观锁门禁）----
# floor 只加载空白页，不 seed、不点计时。
if [[ "$SCENARIO" != floor ]]; then
    post_json /api/habit-sets '{"name":"Bench","color":"#6366f1","version":0}' >/dev/null
    SET_ID=$(api_get /api/habit-sets | python3 -c 'import json,sys; print(json.load(sys.stdin)[0]["id"])')
    post_json /api/habits "{\"set_id\":$SET_ID,\"name\":\"Read\",\"goal_seconds\":1500,\"color\":\"#6366f1\",\"version\":0}" >/dev/null
fi

# ---- 采样 ----
proc_field() { # pid file key
    awk -v k="$2" '$1 == k":" {print $2; exit}' "/proc/$1/$3" 2>/dev/null || true
}

read_proc() { # pid → "pss_kb uss_kb rss_kb cpu_ticks threads"
    local pid=$1
    local smaps="/proc/$pid/smaps_rollup"
    local status="/proc/$pid/status"
    [[ -r "$smaps" && -r "$status" ]] || return 1
    local pss uss rss cpu threads
    pss=$(awk '/^Pss:/ {print $2; exit}' "$smaps")
    uss=$(awk '/^Private_Clean:/ {c=$2} /^Private_Dirty:/ {d=$2} /^Private_Hugetlb:/ {h=$2} END {print c+d+h}' "$smaps")
    rss=$(awk '/^VmRSS:/ {print $2; exit}' "$status")
    threads=$(awk '/^Threads:/ {print $2; exit}' "$status")
    local rest utime stime fields
    rest=$(sed 's/^.*) //' "/proc/$pid/stat" 2>/dev/null) || return 1
    read -r -a fields <<< "$rest"
    utime=${fields[11]:-0}
    stime=${fields[12]:-0}
    cpu=$((utime + stime))
    echo "${pss:-0} ${uss:-0} ${rss:-0} $cpu ${threads:-0}"
}

proc_name() { # pid → 可执行文件名（comm 只有 15 字符，会截断 WebKitWebProcess）
    local pid=$1 exe
    exe=$(readlink "/proc/$pid/exe" 2>/dev/null || true)
    if [[ -n "$exe" ]]; then
        basename "$exe"
    else
        cat "/proc/$pid/comm" 2>/dev/null || true
    fi
}

process_tree() { # root pid → 所有后代 pid
    local root=$1
    python3 - "$root" <<'PY'
import os, sys
root = int(sys.argv[1])
children = {}
for name in os.listdir('/proc'):
    if not name.isdigit():
        continue
    try:
        with open(f'/proc/{name}/stat') as f:
            stat = f.read()
    except OSError:
        continue
    rest = stat.rsplit(') ', 1)
    if len(rest) != 2:
        continue
    fields = rest[1].split()
    if len(fields) < 2:
        continue
    children.setdefault(int(fields[1]), []).append(int(name))
out, stack = [], [root]
while stack:
    pid = stack.pop()
    out.append(pid)
    stack.extend(children.get(pid, []))
print(' '.join(str(p) for p in out))
PY
}

sample_once() { # phase
    local phase=$1 ts
    ts=$(date +%s)
    local pids pid name
    pids=$(process_tree "$APP_PID")
    for pid in $pids; do
        name=$(proc_name "$pid")
        case "$name" in
            server-webview|little-timer-ui|WebKitWebProcess|WebKitNetworkProcess|WebKitGPUProcess) ;;
            *) continue ;;
        esac
        local metrics
        metrics=$(read_proc "$pid") || continue
        echo "$ts,$phase,$name,$pid,${metrics// /,}" >> "$SAMPLES"
    done
    # 合成器单独记录，不参与应用合计
    for pid in $(pgrep -x mutter 2>/dev/null; pgrep -x Xvfb 2>/dev/null); do
        name=$(proc_name "$pid")
        local metrics
        metrics=$(read_proc "$pid") || continue
        echo "$ts,$phase,$name,$pid,${metrics// /,}" >> "$SAMPLES"
    done
}

wait_timer_running() {
    for _ in $(seq 1 40); do
        if api_get /api/timer/state | grep -q '"is_running":true'; then
            return 0
        fi
        sleep 0.5
    done
    return 1
}

run_phase() { # name seconds
    local name=$1 seconds=$2
    local interval=2
    [[ "$SCENARIO" == soak ]] && interval=5
    echo "== 阶段 $name（${seconds}s，采样间隔 ${interval}s）"
    local end=$(( $(date +%s) + seconds ))
    while [[ $(date +%s) -lt $end ]]; do
        sample_once "$name"
        sleep "$interval"
    done
    sample_once "$name"
    shot "$name"
}

if [[ "$SCENARIO" == floor ]]; then
    # 引擎地板：只有冷启动与 idle，没有计时/导航/暂停相位。
    run_phase cold_idle 10
    run_phase idle 20
    # 带壁纸时必须自证该图真的被请求过，否则这一轮不算「带壁纸」。
    if [[ -n "$WALLPAPER_SERVED" ]] && ! wallpaper_was_requested "$OUT/floor-http.log" "$WALLPAPER_SERVED"; then
        echo "--wallpaper 自证失败：$OUT/floor-http.log 里没有对 $WALLPAPER_SERVED 的成功请求，拒绝产出带壁纸数据点" >&2
        exit 1
    fi
else
    if [[ "$SCENARIO" == soak ]]; then
        COLD=15; IDLE=60; TIMER=600; NAV=30; PAUSED=60
    else
        COLD=10; IDLE=20; TIMER=30; NAV=10; PAUSED=10
    fi

    run_phase cold_idle "$COLD"
    run_phase idle "$IDLE"

    # ---- timer：选择习惯 → 开始 → 断言后端真的在跑 ----
    click 309 168          # 打开习惯选择
    click 400 355          # 选第一个习惯
    click 337 499          # 开始
    if ! wait_timer_running; then
        shot timer-start-failed
        echo "计时器没有启动（后端 is_running != true）；截图在 $OUT/screenshots" >&2
        exit 1
    fi
    run_phase timer "$TIMER"

    # ---- nav：习惯 → AI → 计划 → 统计 → 设置 → 专注 ----
    click 306 570
    click 506 570
    click 703 570
    click 700 25
    click 765 25
    click 106 570
    run_phase nav "$NAV"

    # ---- paused：暂停后 CPU/动画应停下 ----
    click 269 499
    run_phase paused "$PAUSED"
fi

cleanup
trap - EXIT INT TERM

# ---- 汇总 ----
detect_webkit_version() {
    if [[ -n "${WEBKIT_VERSION:-}" ]]; then
        printf '%s' "$WEBKIT_VERSION"
        return
    fi
    local v
    v=$(pkg-config --modversion webkit2gtk-4.1 2>/dev/null \
        || pkg-config --modversion webkit2gtk-4.0 2>/dev/null || true)
    if [[ -z "$v" ]]; then
        v=$(rpm -qa --qf '%{VERSION}\n' 'webkit2gtk*' 2>/dev/null | head -1)
    fi
    if [[ -z "$v" ]]; then
        v=$(dpkg-query -W -f='${Version}\n' 'libwebkit2gtk-4.*' 2>/dev/null | head -1)
    fi
    printf '%s' "${v:-unknown}"
}
WEBKIT_VERSION=$(detect_webkit_version)
COMMIT=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)
python3 "$ROOT/scripts/memory_report.py" \
    --samples "$SAMPLES" \
    --out "$OUT/metrics.json" \
    --scenario "$SCENARIO" \
    --time-to-ready-ms "$TIME_TO_READY_MS" \
    --process-breakdown \
    --environment "display=$KIND" \
    --environment "build=webview,embed_ui" \
    --environment "page=$PAGE" \
    --environment "carrier=${FLOOR_CARRIER:-none}" \
    --environment "wallpaper=${WALLPAPER_NAME:-none}" \
    --environment "webkit=$WEBKIT_VERSION" \
    --environment "screen=${SCREEN:-unknown}" \
    --environment "window=${WIN_W}x${WIN_H}" \
    --environment "runner=${PERF_RUNNER:-local}" \
    --environment "commit=$COMMIT"

python3 - "$OUT/metrics.json" <<'PY'
import json, sys
m = json.load(open(sys.argv[1]))
env = m["environment"]
print(f"scenario={m['scenario']} display={env.get('display')} build={env.get('build')} page={env.get('page')} webkit={env.get('webkit')} time_to_ready={m.get('time_to_ready_ms')}ms")
print(f"{'phase':<10}{'samples':>8}{'dur_s':>8}{'pss_mb':>10}{'uss_mb':>10}{'rss_mb':>10}{'cpu_%':>8}")
for p in m["phases"]:
    s = p["summary"]
    print(f"{p['name']:<10}{p['samples']:>8}{p['duration_s']:>8}{s['pss_mb']:>10}{s['uss_mb']:>10}{s['rss_mb']:>10}{s['cpu_pct']:>8}")
s = m["summary"]
line = f"summary: idle_pss={s['idle_pss_mb']}MB idle_cpu={s['idle_cpu_pct']}%"
if "timer_pss_mb" in s:
    slope = s["soak_slope_mb_per_min"]
    slope_text = "n/a" if slope is None else f"{slope}MB/min"
    line += f" timer_pss={s['timer_pss_mb']}MB timer_cpu={s['timer_cpu_pct']}% slope={slope_text}"
print(line)
if "by_process" in s:
    print("by_process (idle):")
    for name, p in s["by_process"].items():
        print(f"  {name:<22}{p['pss_mb']:>10.1f}MB{p['cpu_pct']:>8.1f}%")
PY
echo "产物: $OUT"
