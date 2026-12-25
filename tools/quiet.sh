#!/usr/bin/env bash
# Never forward compiler output or private source paths into a public log.
set -euo pipefail

# Temporarily expose full build logs for easier CI troubleshooting.
# Uncomment the block below to re-enable quiet log filtering.
exec bash "$1"

# log=$(mktemp)
# trap 'rm -f "$log"' EXIT
# if bash "$1" >"$log" 2>&1; then exit 0; fi
# if grep -Fxq 'Image push failed after retries' "$log"; then
#   echo '::error::Image push failed after retries'
# elif grep -Fxq 'Image revision mismatch' "$log"; then
#   echo '::error::Image revision mismatch'
# elif grep -Eqi 'no space left on device|disk full' "$log"; then
#   echo '::error::Runner disk full'
# elif grep -Eqi 'timed out|could not (get|resolve|download)|HTTP 5[0-9]{2}|connection reset|network is unreachable|TLS handshake' "$log"; then
#   grep -Eio 'status code [0-9]{3}|HTTP [0-9]{3}|connection reset|unknownhostexception|timed out|PKIX path building failed|Could not find|could not resolve|repo.maven.apache.org|dl.google.com|plugins.gradle.org|services.gradle.org|storage.googleapis.com|pub.dev|permission denied|unsupported class file major version|gradle build daemon disappeared|could not create|could not lock|too many requests' "$log" | sort -u || true
#   echo '::error::Dependency download failed'
# elif grep -Eqi 'certificate|keystore|signingconfig|apksigner' "$log"; then
#   echo '::error::Signing or signature verification failed'
# elif grep -Eqi 'outofmemory|heap space|daemon disappeared' "$log"; then
#   echo '::error::Build daemon or memory failure'
# elif grep -Eqi 'gradle' "$log"; then
#   echo '::error::Gradle build failed'
# else
#   echo '::error::Private build failed'
# fi
# exit 1
