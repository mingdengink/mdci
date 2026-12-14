#!/usr/bin/env bash
set -euo pipefail
cd src
umask 077
mkdir -p assets/files
cert=assets/files/manager_signing_cert.pfx
trap 'rm -f "$cert"' EXIT
printf '%s' "$PFX" | base64 -d > "$cert"
unset PFX
pwsh -NoProfile -File scripts/build-msix.ps1
test -s build/windows/x64/runner/Release/manager.msix
