#!/bin/bash
# 构建 Android APK
# 用法: ./scripts/build-android.sh [--package-only]
#
#   --package-only   仅运行 Gradle 打包（假设 .so 已编译好）

set -e

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(dirname "$SCRIPT_DIR")"
cd "$PROJECT_ROOT"

PACKAGE_ONLY=false
for arg in "$@"; do
    case $arg in
        --package-only) PACKAGE_ONLY=true ;;
    esac
done

echo "=== Building Android APK ==="

if [ "$PACKAGE_ONLY" = "false" ]; then
    echo "--- Generate bindings ---"
    bash "$SCRIPT_DIR/generate-bindings.sh" --android

    # Vite 会把绑定内联进 dist/index.html
    echo "--- Frontend ---"
    cd assets
    pnpm install
    # ANDROID_COMPAT=1：把 Tailwind v4 / daisyUI 5 的现代 CSS 语法降级到 Chrome 92
    # （@layer 展平 / oklch→rgb / 去 :has() / dvh→vh）。Android 设备的 WebView 可能停在
    # 华为 EMUI 9 的 Huawei WebView 12.x（内核 Chrome 92），那里不认 @layer → 整页无样式。
    # 详见 assets/postcss.android-compat.mjs；web / 桌面端不设该变量，保持现代 CSS。
    ANDROID_COMPAT=1 pnpm run build
    cd ..

    # 同步到 Go embed 路径（index.html + fonts + audio + 可选 i18n）。
    # 不能只 cp index.html：音频已不再内联进 index.html，而是按 /audio/*.mp3
    # 绝对路径加载、字体同理，Android 的 UI 全部来自 //go:embed all:assets
    # (main_android.go)，漏拷会变成 404 → 完成提示音静默丢失。
    bash "$SCRIPT_DIR/stage-embedded-ui.sh"

    # 确保 runtime.js 注入存在 (幂等: 只加一次)
    if ! grep -q 'src="/wails/runtime.js"' neo-src/cmd/server/assets/index.html; then
        sed -i 's|</head>|<script type="module" src="/wails/runtime.js"></script></head>|' \
            neo-src/cmd/server/assets/index.html
    fi

    # 产物闸门：进 APK 的这份 index.html 不得含 Chrome 92 不认的语法
    # （@layer / oklch / :has() / dvh / 未保护的 color-mix），
    # 否则老 WebView 上整页无样式。详见 assets/postcss.android-compat.mjs。
    node "$SCRIPT_DIR/check-android-css-compat.mjs" neo-src/cmd/server/assets/index.html
fi

# 复制 runtime.js 到 Android assets（需要 Wails 运行时）
mkdir -p android/app/src/main/assets/wails
WAILS_MOD_DIR="$(cd "$PROJECT_ROOT/neo-src" && go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v3)"
if [ -z "$WAILS_MOD_DIR" ] || [ ! -f "$WAILS_MOD_DIR/internal/assetserver/bundledassets/runtime.js" ]; then
    echo "Error: could not resolve Wails v3 runtime.js ('go list -m' failed or file missing, module dir: ${WAILS_MOD_DIR:-<empty>})" >&2
    exit 1
fi
cp "$WAILS_MOD_DIR/internal/assetserver/bundledassets/runtime.js" android/app/src/main/assets/wails/runtime.js

# Go → Android .so
NDK_ROOT="${ANDROID_NDK_HOME:-$ANDROID_HOME/ndk/26.3.11579264}"
if [ ! -d "$NDK_ROOT" ]; then
    echo "Error: Android NDK not found at $NDK_ROOT"
    echo "Set ANDROID_NDK_HOME or ANDROID_HOME/ndk/26.3.11579264"
    exit 1
fi

HOST_TAG="$(uname -s | grep -q Darwin && echo darwin-x86_64 || echo linux-x86_64)"
TOOLCHAIN="$NDK_ROOT/toolchains/llvm/prebuilt/$HOST_TAG"

mkdir -p android/app/src/main/jniLibs/arm64-v8a
mkdir -p android/app/src/main/jniLibs/x86_64

echo "--- Go shared lib: arm64-v8a ---"
(cd neo-src && \
CC="$TOOLCHAIN/bin/aarch64-linux-android21-clang" \
CXX="$TOOLCHAIN/bin/aarch64-linux-android21-clang++" \
CGO_ENABLED=1 GOOS=android GOARCH=arm64 \
    go build -buildmode=c-shared -tags android,debug -buildvcs=false \
    -o ../android/app/src/main/jniLibs/arm64-v8a/libwails.so ./cmd/server)

echo "--- Go shared lib: x86_64 ---"
(cd neo-src && \
CC="$TOOLCHAIN/bin/x86_64-linux-android21-clang" \
CXX="$TOOLCHAIN/bin/x86_64-linux-android21-clang++" \
CGO_ENABLED=1 GOOS=android GOARCH=amd64 \
    go build -buildmode=c-shared -tags android,debug -buildvcs=false \
    -o ../android/app/src/main/jniLibs/x86_64/libwails.so ./cmd/server)

echo "--- Gradle assembleDebug ---"
cd android
./gradlew assembleDebug
cd ..
mkdir -p bin
cp android/app/build/outputs/apk/debug/app-debug.apk bin/LittleTimer.apk

echo "=== APK: bin/LittleTimer.apk ==="
