#!/usr/bin/env bash
set -euo pipefail
case "$PROJECT" in
  server|manager|client|website|aistudio) ;;
  *) exit 1 ;;
esac
if [[ "$SOURCE" == main ]]; then
  ref=refs/heads/main
elif [[ "$SOURCE" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  ref="refs/tags/$SOURCE"
else
  echo "Expected main or vX.Y.Z"; exit 1
fi
if [[ -z "${READ_KEY:-}" ]]; then echo 'Missing read-only deploy key'; exit 1; fi
umask 077
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
printf '%s\n' "$READ_KEY" | tr -d '\r' > "$dir/key"
unset READ_KEY
echo 'github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl' > "$dir/hosts"
export GIT_SSH_COMMAND="ssh -F /dev/null -i '$dir/key' -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile='$dir/hosts'"
if [[ "$PROJECT" == manager && -n "${MANAGER_SHA:-}" ]]; then
  [[ "$MANAGER_SHA" =~ ^[0-9a-f]{40}$ ]]
  ref="$MANAGER_SHA"
fi
git init -q src
git -C src fetch -q --no-tags --depth=1 "git@github.com:mingdengink/$PROJECT.git" "$ref"
git -C src checkout -q --detach FETCH_HEAD
if [[ "$PROJECT" == manager && "$SOURCE" != main ]]; then
  [[ "v$(awk '/^version:/ {print $2}' src/pubspec.yaml | cut -d+ -f1 | tr -d '\r')" == "$SOURCE" ]]
fi
