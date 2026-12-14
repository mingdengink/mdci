#!/usr/bin/env bash
set -euo pipefail
cd src
umask 077
trap 'rm -f android/key.jks android/key.properties' EXIT
printf '%s' "$JKS" | base64 -d > android/key.jks
printf '%s' "$PROPS" | base64 -d > android/key.properties
unset JKS PROPS
flutter config --jdk-dir "$JAVA_HOME"
export GRADLE_OPTS="-Dorg.gradle.internal.http.connectionTimeout=60000 -Dorg.gradle.internal.http.socketTimeout=120000"
for attempt in 1 2 3; do
  log=$(mktemp)
  if flutter build apk --release --target-platform android-arm64 --split-per-abi >"$log" 2>&1; then
    rm -f "$log"
    break
  fi
  if [[ "$attempt" == 3 ]] || ! grep -Eqi 'timed out|connection reset|HTTP.*(429|50[0234])|status code (429|50[0234])|could not (GET |HEAD |download )|temporary failure' "$log"; then
    cat "$log"
    rm -f "$log"
    exit 1
  fi
  rm -f "$log"
  sleep "$((attempt * 15))"
done
tools=$(ls -d "$ANDROID_HOME"/build-tools/* | sort -V | tail -1)
"$tools/apksigner" verify build/app/outputs/flutter-apk/app-arm64-v8a-release.apk
