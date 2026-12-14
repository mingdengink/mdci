#!/usr/bin/env bash
# Never forward compiler output or private source paths into a public log.
set -euo pipefail
log=$(mktemp)
trap 'rm -f "$log"' EXIT
if bash "$1" >"$log" 2>&1; then exit 0; fi
if grep -Eqi 'no space left on device|disk full' "$log"; then
  echo '::error::Runner disk full'
elif grep -Eqi 'timed out|could not (get|resolve|download)|HTTP 5[0-9]{2}|connection reset|network is unreachable|TLS handshake' "$log"; then
  echo '::error::Dependency download failed'
elif grep -Eqi 'certificate|keystore|signingconfig|apksigner' "$log"; then
  echo '::error::Signing or signature verification failed'
elif grep -Eqi 'outofmemory|heap space|daemon disappeared' "$log"; then
  echo '::error::Build daemon or memory failure'
elif grep -Eqi 'gradle' "$log"; then
  echo '::error::Gradle build failed'
else
  echo '::error::Private build failed'
fi
exit 1
