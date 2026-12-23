#!/usr/bin/env bash
# Executed on an isolated runner, with no business checkout.
set -euo pipefail
set +x
umask 077
[[ $SOURCE =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ && $DIGEST =~ ^sha256:[a-f0-9]{64}$ ]] || exit 64
case "$PROJECT" in
  kserver|kmanager) repo=kaoyan_${PROJECT#k} ;;
  server|manager|client|website|aistudio) repo=$PROJECT ;;
  *) exit 64 ;;
esac
[[ $DEPLOY_HOST =~ ^[A-Za-z0-9][A-Za-z0-9.-]*$ && -n $DEPLOY_KEY && -n $KNOWN_HOSTS ]] || exit 64
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
printf '%s\n' "$DEPLOY_KEY" > "$dir/key"
printf '%s\n' "$KNOWN_HOSTS" > "$dir/hosts"
unset DEPLOY_KEY KNOWN_HOSTS
if ! ssh -F /dev/null -T -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes \
  -o ConnectTimeout=25 -o ServerAliveInterval=15 -o ServerAliveCountMax=4 \
  -o GlobalKnownHostsFile=/dev/null -o UserKnownHostsFile="$dir/hosts" -i "$dir/key" \
  "mddeploy@$DEPLOY_HOST" "$SOURCE $DIGEST swr" >"$dir/result" 2>"$dir/error"; then
  if grep -Eqi 'Permission denied|Host key verification failed' "$dir/error"; then
    echo "::error::SSH authentication failed"
  elif grep -Eqi 'timed out|refused|unreachable' "$dir/error"; then
    echo "::error::SSH connection failed"
  else
    echo "::error::Remote deployment failed"
  fi
  exit 1
fi
grep -Fxq "$repo $SOURCE ready" "$dir/result" || { echo "::error::Service not ready"; exit 1; }
awk '/^retain / {print $2}' "$dir/result" > "$RUNNER_TEMP/retain.txt"
grep -Fxq "$DIGEST" "$RUNNER_TEMP/retain.txt" || { echo "::error::Image digest mismatch"; exit 1; }
echo "Deployment health check passed."
