#!/usr/bin/env bash
# Build the Gio spike as an Android APK with gogio.
#
# Needs: ANDROID_HOME (SDK with platforms/android-33, build-tools/33.0.2,
# ndk/25.1.8937393), a JDK (javac/keytool), ~/.android/debug.keystore.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
cd "$HERE"

export ANDROID_HOME=${ANDROID_HOME:-$HOME/.local/share/android/Sdk}
export ANDROID_NDK_HOME=${ANDROID_NDK_HOME:-$ANDROID_HOME/ndk/25.1.8937393}
export JAVA_HOME=${JAVA_HOME:-$(dirname "$(dirname "$(readlink -f "$(command -v javac)")")")}
export PATH="$JAVA_HOME/bin:$PATH"
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
export GOTOOLCHAIN=local

mkdir -p build/android
go run gioui.org/cmd/gogio@v0.10.3 \
  -target android \
  -arch arm64 \
  -appid com.littletimer.spike.gio \
  -name gio-widgets \
  -minsdk 23 -targetsdk 33 \
  -ldflags "-s -w" \
  -o build/android/gio-widgets.apk \
  .

ls -lh build/android/gio-widgets.apk
sha256sum build/android/gio-widgets.apk
