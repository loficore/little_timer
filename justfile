set shell := ["bash", "-eu", "-c"]
set dotenv-load

import? "justfile.local"

SSH_TARGET := env_var_or_default("MY_ACT_SSH_TARGET", "")
REMOTE_PATH := env_var_or_default("MY_ACT_REMOTE_PATH", "")
ROOT := justfile_directory()

# WebView 构建标签：默认链 webkit2gtk-4.0。只有 4.1 开发包的机器
# （Fedora 43+、Ubuntu 24.04）在 justfile.local 里 export
# WEBVIEW_TAGS=webview,webkit41。
#
# 这里只给出「进程环境里没有该变量时」的兜底值。真正生效的值在 recipe 运行时
# 从环境读（见各 recipe 的 ${WEBVIEW_TAGS:-...}）：justfile.local 的 export
# 只注入 recipe 进程的环境，解析期 env_var_or_default 读不到它，
# 只用 {{webview_tags}} 会让本机设置静默失效。
webview_tags := env_var_or_default("WEBVIEW_TAGS", "webview")

ci-run: go-build-check frontend-check

act:
        @if [ -n "{{SSH_TARGET}}" ]; then \
            echo "=== [远程调试] 通过 SSH 在 {{SSH_TARGET}} 运行 act ==="; \
            just r-act-start; \
        else \
            echo "=== [本地调试] 在当前机器运行 act ==="; \
            act --secret-file .act.env -P ubuntu-latest=catthehacker/ubuntu:act-latest; \
        fi

frontend-check:
        @cd assets && pnpm run lint && pnpm run build:check

frontend-build:
        @cd assets && pnpm install && pnpm run build

go_src := justfile_directory() / "neo-src"

# 用户可见版本号只由 scripts/ci-version.sh 计算（RELEASE_TAG → 当前 tag →
# 短 commit），与 release 流水线是同一份规则。通过 ldflags 注入 app.Version，
# UI 的 /api/version 直接读它 —— 不在源码里写死版本。
app_version := `bash scripts/ci-version.sh --print`

# go-sqlite3 是 cgo-only，构建需要 CGO_ENABLED=1 + 一个 C 编译器。
# 优先 zig cc（自带 libc，CI 无 gcc 时兜底），其次 gcc / clang / cc。
export CC := `command -v zig >/dev/null 2>&1 && echo "zig cc" || (command -v gcc >/dev/null 2>&1 && echo gcc || (command -v clang >/dev/null 2>&1 && echo clang || echo cc))`
export CGO_ENABLED := "1"

go-build:
        @cd {{go_src}} && go build -ldflags "-X little-timer/internal/app.Version={{app_version}}" -o bin/server ./cmd/server

# 核心二进制：不带 webview tag，不链 GTK/WebKit（只链 libc）。
go-build-core:
        @cd {{go_src}} && go build -tags embed_ui -ldflags "-X little-timer/internal/app.Version={{app_version}}" -o bin/little-timer ./cmd/server

# 窗口二进制：只负责开一个 webview 窗口，由核心按需拉起。
go-build-ui:
        @cd {{go_src}} && go build -tags "${WEBVIEW_TAGS:-{{webview_tags}}}" -o bin/little-timer-ui ./cmd/server

go-test:
        @cd {{go_src}} && go test ./...

go-test-race:
        @cd {{go_src}} && go test -race ./...

go-vet:
        @cd {{go_src}} && go vet ./...

go-tidy:
        @cd {{go_src}} && go mod tidy

go-lint: go-vet

go-build-check: go-tidy go-vet go-test

go-dev host="":
        #!/usr/bin/env bash
        set -e
        trap 'kill $VITE_PID $GO_PID 2>/dev/null; exit 0' INT TERM

        # 端口占用探测：Linux 用 ss；msys2 没有 iproute2（无 ss），退回 bash
        # 内建的 /dev/tcp。两条路径都不需要额外工具，Windows 与 Linux 同形。
        port_in_use() {
            local port=$1
            if command -v ss >/dev/null 2>&1; then
                ss -tlnp 2>/dev/null | grep -q ":${port} "
            else
                (exec 3<>"/dev/tcp/127.0.0.1/${port}") 2>/dev/null
            fi
        }

        find_available_port() {
            local port=$1
            while port_in_use "$port"; do
                port=$((port + 1))
            done
            echo "$port"
        }

        GO_PORT=$(find_available_port 8013)
        export BACKEND_PORT=$GO_PORT

        HOST_FLAG=""
        if [ -n "{{host}}" ]; then
            HOST_FLAG="--host"
        fi

        echo "=== 启动前端 Dev Server ==="
        cd assets && pnpm run dev $HOST_FLAG &
        VITE_PID=$!
        cd ..
        echo "等待前端服务启动..."
        sleep 3

        echo "=== 启动 Go 后端 ==="
        cd {{go_src}} && go build -ldflags "-X little-timer/internal/app.Version={{app_version}}" -o bin/server ./cmd/server && bin/server serve --http-only --port $GO_PORT 2>&1 &
        GO_PID=$!

        FRONTEND_URL="http://localhost:5173"
        if [ -n "{{host}}" ]; then
            FRONTEND_URL="http://0.0.0.0:5173"
        fi

        echo ""
        echo "=== 服务已启动 ==="
        echo "前端: $FRONTEND_URL"
        echo "Go API: http://localhost:$GO_PORT"
        echo ""
        echo "按 Ctrl+C 停止所有服务"
        wait

go-dev-webview:
        #!/usr/bin/env bash
        set -e
        trap 'kill $VITE_PID $GO_PID 2>/dev/null; exit 0' INT TERM

        # 端口占用探测：Linux 用 ss；msys2 没有 iproute2（无 ss），退回 bash
        # 内建的 /dev/tcp。两条路径都不需要额外工具，Windows 与 Linux 同形。
        port_in_use() {
            local port=$1
            if command -v ss >/dev/null 2>&1; then
                ss -tlnp 2>/dev/null | grep -q ":${port} "
            else
                (exec 3<>"/dev/tcp/127.0.0.1/${port}") 2>/dev/null
            fi
        }

        find_available_port() {
            local port=$1
            while port_in_use "$port"; do
                port=$((port + 1))
            done
            echo "$port"
        }

        GO_PORT=$(find_available_port 8013)
        export BACKEND_PORT=$GO_PORT

        echo "=== 启动前端 Dev Server ==="
        cd assets && pnpm run dev &
        VITE_PID=$!
        cd ..
        echo "等待前端服务启动..."
        sleep 3

        echo "=== 启动 Go 后端 (webview) ==="
        # webview 由 build tag 门控(internal/webview/native.go),不带 -tags webview
        # 编出来的是桩,窗口永远起不来。默认链 gtk3+webkit2gtk-4.0;
        # 只有 4.1 开发包的机器设 WEBVIEW_TAGS=webview,webkit41。
        cd {{go_src}} && go build -tags "${WEBVIEW_TAGS:-{{webview_tags}}}" -o bin/server ./cmd/server && bin/server serve --webview --port $GO_PORT &
        GO_PID=$!

        echo ""
        echo "=== 服务已启动 ==="
        echo "前端: http://localhost:5173"
        echo "Go API + WebView: http://localhost:$GO_PORT"
        echo ""
        echo "按 Ctrl+C 停止所有服务"
        wait

# 两个变量缺一不可 —— LT_WEBKIT_DEBUG 开 developer extras,WEBKIT_INSPECTOR_SERVER 给监听地址。
# 需要本机有 gtk/webkit 开发包(EL9 没有,在调试机上跑)。
# 带 WebKit 远程 inspector 的 webview 开发运行:profile/timeline/memory 都在浏览器里看。
webview-inspect:
        #!/usr/bin/env bash
        set -e
        export LT_WEBKIT_DEBUG=1
        export WEBKIT_INSPECTOR_SERVER="${WEBKIT_INSPECTOR_SERVER:-127.0.0.1:2222}"
        export WEBKIT_INSPECTOR_HTTP_SERVER="${WEBKIT_INSPECTOR_HTTP_SERVER:-127.0.0.1:2224}"
        echo "inspector 列表页: http://${WEBKIT_INSPECTOR_HTTP_SERVER} (旧版 WebKit 用 http://${WEBKIT_INSPECTOR_SERVER}) —— 同机浏览器打开,选 Little Timer → Inspect"
        just go-dev-webview

# 无头 Mutter（Wayland + Xwayland 虚拟显示器）里跑 webview 开发流程。
# 不依赖已登录桌面:从 SSH 会话就能起窗口。脚本把 DISPLAY/XAUTHORITY 写到
# ${TMPDIR:-/tmp}/little-timer-headless/display.env;另开一个 shell source 它,
# 就能用 xdotool 点击、ffmpeg -window_id 截窗口。需要 gtk/webkit 开发包(同 go-dev-webview)。
# 换 state 目录: LT_HEADLESS_STATE_DIR=/path just webview-headless
# 无头 Mutter（Wayland + Xwayland）里跑 webview 开发流程：从 SSH 起窗口，display.env 供 xdotool/截图
webview-headless:
        #!/usr/bin/env bash
        set -e
        {{ROOT}}/scripts/webview-headless.sh -- just go-dev-webview

# WebView 生产形态二进制，供 headless/内存测量使用：
# 核心（embed_ui，带内嵌前端）与窗口（little-timer-ui，独立子进程）两个都要，
# 核心启动时在同目录找 little-timer-ui。
webview-build: stage-ui
        @cd {{go_src}} && go build -tags "${WEBVIEW_TAGS:-{{webview_tags}}}" -o bin/little-timer-ui ./cmd/server
        @cd {{go_src}} && go build -tags "${WEBVIEW_TAGS:-{{webview_tags}}},embed_ui" -o bin/server-webview ./cmd/server

# 在无头 Mutter/Xvfb 里跑固定内存/CPU 场景，产物在 perf-out/memory-<时间戳>。
webview-memory: webview-build
        #!/usr/bin/env bash
        set -e
        {{ROOT}}/scripts/measure-webview-memory.sh --scenario smoke \
            --out "perf-out/memory-$(date +%Y%m%d-%H%M%S)"

# 持续帧率计贴进真前端产物:构建 dist → 注入 assets/devprobe/cadence.js → vite preview 顶住 :5173 → 起 -tags webview 二进制。
# 必须用 preview:apiClientSingleton 的 baseUrl 取 window.location.origin,纯静态服务器给不了 /api。
# dist 每次 pnpm build 重生成,注入是临时的,不改 assets/src 任何源文件。
# 判读:idle 与 click 两行都 ~32ms → 成本在前端渲染侧;idle ~32 而 click ~200 → 成本在 WebKit 原生提交/绘制,用 scripts/collect-webkit-perf.sh 的 self-top.txt 收口。
# 需要本机有 gtk/webkit 开发包(EL9 没有,在调试机上跑);wails/runtime.js 桩不写会白屏(已知问题 4)。
webview-cadence:
        #!/usr/bin/env bash
        set -e
        export BACKEND_PORT=8013
        export LT_WEBKIT_DEBUG=1
        LOGF="$PWD/perf-out/cadence-$(date +%Y%m%d-%H%M%S).log"
        mkdir -p perf-out
        echo "留档: [CAD] 行随 LT_WEBKIT_DEBUG 回传终端,整段 tee 到 $LOGF"
        # 调试机 justfile.local 常年 export WEBKIT_DISABLE_DMABUF_RENDERER := "1";
        # CADENCE_CLEAR_DMABUF=1 只在本 recipe 的子进程里撤掉它(矩阵 B/D 格),不改 justfile.local。
        if [ "${CADENCE_CLEAR_DMABUF:-0}" = "1" ]; then unset WEBKIT_DISABLE_DMABUF_RENDERER; fi
        (cd assets && pnpm build)
        mkdir -p assets/dist/wails
        printf 'export const Call = { ByID: () => { throw new Error("wails runtime stub"); } };\nexport const CancellablePromise = class {};\nexport const Create = {};\n' > assets/dist/wails/runtime.js
        cp assets/devprobe/cadence.js assets/dist/cadence.js
        printf '<script src="/cadence.js"></script>\n' >> assets/dist/index.html
        echo "=== 启动静态预览 + Go 后端 (webview) ==="
        (cd assets && exec pnpm exec vite preview --port 5173 --strictPort) &
        PREVIEW_PID=$!
        until ss -tln | grep -q ':5173 '; do sleep 0.2; done
        trap 'kill $PREVIEW_PID 2>/dev/null; pkill -f "vite preview --port 5173" 2>/dev/null' EXIT INT TERM
        cd {{go_src}} && go build -tags "${WEBVIEW_TAGS:-{{webview_tags}}}" -o bin/server ./cmd/server
        bin/server serve --webview --port $BACKEND_PORT 2>&1 | tee "$LOGF"

go-run: go-build
        @{{go_src}}/bin/server serve

go-clean:
        @rm -rf {{go_src}}/bin

stage-ui:
        #!/usr/bin/env bash
        set -euo pipefail
        cd {{ROOT}}/assets
        [ -d node_modules ] || pnpm install
        pnpm run build
        {{ROOT}}/scripts/stage-embedded-ui.sh

go-build-embed: stage-ui
        @cd {{go_src}} && go build -tags embed_ui -o bin/server ./cmd/server

apk:
        @./scripts/build-android.sh

apk-package:
        @./scripts/build-android.sh --package-only

bindings:
        @./scripts/generate-bindings.sh

webview-image:
        @podman build --network=host -f Containerfile -t little-timer-webview:latest \
                --build-arg HTTP_PROXY=${HTTP_PROXY:-} \
                --build-arg HTTPS_PROXY=${HTTPS_PROXY:-} \
                --build-arg http_proxy=${http_proxy:-${HTTP_PROXY:-}} \
                --build-arg https_proxy=${https_proxy:-${HTTPS_PROXY:-}} \
                .

# 容器内构建（宿主没装 gtk/webkit 开发包时用；产物是 neo-src/bin/server）。
webview-build-container:
        @podman run --rm --network=host -e "WEBVIEW_TAGS=${WEBVIEW_TAGS:-{{webview_tags}}}" -v "{{ROOT}}:/workspace:Z" -v little-timer-gomod:/root/go/pkg/mod -v little-timer-gocache:/root/.cache/go-build -w /workspace little-timer-webview:latest bash -c 'mkdir -p neo-src/bin && cd neo-src && go build -tags "$WEBVIEW_TAGS,embed_ui" -o bin/server ./cmd/server && cd .. && bash scripts/generate-bindings.sh'

# 打包发布产物：前端 build + go build (embed_ui) + tar.gz 到 dist/
# 用法: just package [version] [embed_ui]
#   version   默认由 scripts/ci-version.sh 计算（tag 或短 commit）
#   embed_ui  默认值 = true；传 false 关闭（产物无界面）
package version="" embed_ui="true":
        #!/usr/bin/env bash
        set -euo pipefail
        ver="{{version}}"
        if [ -z "$ver" ]; then
            ver="$(bash {{ROOT}}/scripts/ci-version.sh --print)"
        fi
        if [ "{{embed_ui}}" = "true" ]; then tag="embed_ui"; else tag=""; fi
        if [ "{{embed_ui}}" = "true" ]; then
            cd {{ROOT}}/assets
            [ -d node_modules ] || pnpm install
            pnpm run build
            {{ROOT}}/scripts/stage-embedded-ui.sh
        fi
        cd {{ROOT}}/neo-src
        go build -tags "$tag" -ldflags="-s -w -X little-timer/internal/app.Version=$ver" -o bin/little-timer ./cmd/server
        stage={{ROOT}}/dist/stage
        rm -rf "$stage"
        mkdir -p "$stage"
        cp bin/little-timer "$stage/"
        sanitized="$(echo "$ver" | sed -E 's/[^A-Za-z0-9._-]/_/g')"
        mkdir -p {{ROOT}}/dist
        tar -czf {{ROOT}}/dist/little-timer-${sanitized}-linux-x86_64.tar.gz -C "$stage" .
        echo "✅ {{ROOT}}/dist/little-timer-${sanitized}-linux-x86_64.tar.gz"

# 本地 rpm / deb 打包。依赖检查与构建细节见 docs/linux-packaging.md。
package-rpm version="":
        @{{ROOT}}/scripts/package-linux.sh rpm {{version}}

package-deb version="":
        @{{ROOT}}/scripts/package-linux.sh deb {{version}}

package-linux version="":
        @{{ROOT}}/scripts/package-linux.sh all {{version}}

default: go-dev