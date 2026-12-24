#!/usr/bin/env bash
set -euo pipefail
case "$PROJECT" in
  server|manager|client|website|aistudio) repo=tutor_$PROJECT ;;
  kserver|kmanager) repo=kaoyan_${PROJECT#k} ;;
  *) exit 1 ;;
esac
if [[ -z "${READ_KEY:-}" ]]; then echo 'Missing read-only deploy key'; exit 1; fi
umask 077
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
printf '%s\n' "$READ_KEY" | tr -d '\r' > "$dir/key"
unset READ_KEY
echo 'github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl' > "$dir/hosts"
export GIT_SSH_COMMAND="ssh -F /dev/null -i '$dir/key' -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile='$dir/hosts'"
remote="git@github.com:mingdengink/$repo.git"
if [[ "${1:-}" == resolve ]]; then
  if [[ -z "${TAG_ID:-}" ]]; then
    source=main
    revision=$(git ls-remote --exit-code "$remote" refs/heads/main | cut -f1)
  else
    [[ $TAG_ID =~ ^[0-9a-f]{40}$ ]]
    git ls-remote --tags "$remote" 'refs/tags/v*' > "$dir/tags"
    ref=$(awk -v id="$TAG_ID" '$1 == id {print $2}' "$dir/tags")
    [[ $ref =~ ^refs/tags/v20[0-9]{2}\.[1-9][0-9]{2,3}\.[1-9][0-9]?$ ]]
    # An old dispatch must never select an earlier release.
    latest=$(awk '$2 ~ /^refs\/tags\/v20[0-9]{2}\.[1-9][0-9]{2,3}\.[1-9][0-9]?$/ {print $2}' "$dir/tags" | sort -V | tail -1)
    [[ "$ref" == "$latest" ]] || exit 65
    source=${ref#refs/tags/}
    [[ -z "${DISPLAY_VERSION:-}" || "$DISPLAY_VERSION" == "$source" ]]
    revision=$(awk -v ref="$ref^{}" '$2 == ref {print $1}' "$dir/tags")
  fi
  [[ $revision =~ ^[0-9a-f]{40}$ ]]
  printf 'source=%s\nrevision=%s\n' "$source" "$revision" >> "$GITHUB_OUTPUT"
  exit 0
fi
ref=${REVISION:-refs/heads/main}
[[ $ref =~ ^[0-9a-f]{40}$ || ( $SOURCE == main && $ref == refs/heads/main ) ]]
git init -q src
git -C src fetch -q --no-tags --depth=1 "$remote" "$ref"
git -C src checkout -q --detach FETCH_HEAD
if [[ "$PROJECT" == manager && "$SOURCE" != main ]]; then
  [[ "v$(awk '/^version:/ {print $2}' src/pubspec.yaml | cut -d+ -f1 | tr -d '\r')" == "$SOURCE" ]]
fi
