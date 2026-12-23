#!/usr/bin/env bash
set -euo pipefail
script="$(cd "$(dirname "$0")" && pwd)/source.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export PROJECT=kserver READ_KEY=dummy GITHUB_OUTPUT="$tmp/result"
export GIT_AUTHOR_NAME=test GIT_COMMITTER_NAME=test
export GIT_AUTHOR_EMAIL=test@example.invalid GIT_COMMITTER_EMAIL=test@example.invalid
git init -qb main repo
git -C repo commit --allow-empty -qm fixture
git -C repo tag -a v2026.1215.9 -m old
git -C repo tag -a v2026.1215.10 -m current
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="url.$tmp/repo.insteadOf"
export GIT_CONFIG_VALUE_0=git@github.com:mingdengink/kaoyan_server.git
export GIT_ALLOW_PROTOCOL=file
for invalid in v2026.1215.10 "$(git -C repo rev-parse v2026.1215.9)" "$(git -C repo rev-parse HEAD)"; do
  if TAG_ID="$invalid" bash "$script" resolve; then exit 1; fi
done
export TAG_ID=$(git -C repo rev-parse v2026.1215.10)
if DISPLAY_VERSION=v2026.1215.9 bash "$script" resolve; then exit 1; fi
DISPLAY_VERSION=v2026.1215.10 bash "$script" resolve
grep -Fxq source=v2026.1215.10 result
export SOURCE=v2026.1215.10
REVISION=$(git -C repo rev-parse HEAD)
export REVISION
grep -Fxq "revision=$REVISION" result
git -C repo commit --allow-empty -qm later
bash "$script"
[[ $(git -C src rev-parse HEAD) == "$REVISION" ]]
