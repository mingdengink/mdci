#!/usr/bin/env bash
set -euo pipefail
cd src
umask 077
trap 'rm -f android/key.jks android/key.properties' EXIT
printf '%s' "$JKS" | base64 -d > android/key.jks
printf '%s' "$PROPS" | base64 -d > android/key.properties
unset JKS PROPS
flutter config --jdk-dir "$JAVA_HOME"
flutter build apk --release --target-platform android-arm64 --split-per-abi
tools=$(ls -d "$ANDROID_HOME"/build-tools/* | sort -V | tail -1)
"$tools/apksigner" verify build/app/outputs/flutter-apk/app-arm64-v8a-release.apk
