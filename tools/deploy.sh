#!/usr/bin/env bash
# Executed on an isolated runner, with no business checkout.
set -euo pipefail
set +x
umask 077
[[ $SOURCE =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ && $DIGEST =~ ^sha256:[a-f0-9]{64}$ ]] || exit 64
[[ $PROJECT =~ ^(server|manager|client|website|aistudio)$ ]] || exit 64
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
  echo "::error::Deployment failed. Check the deployment gate, host key and server logs."
  exit 1
fi
grep -Fxq "$PROJECT $SOURCE ready" "$dir/result" || exit 1
awk '/^retain / {print $2}' "$dir/result" > "$RUNNER_TEMP/retain.txt"
grep -Fxq "$DIGEST" "$RUNNER_TEMP/retain.txt" || exit 1
echo "Deployment health check passed."
