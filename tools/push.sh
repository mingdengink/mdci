#!/usr/bin/env bash
set -euo pipefail
umask 077
registry=swr.ap-southeast-1.myhuaweicloud.com
tag=$BUILD_ID
if [[ $SOURCE != main ]]; then
  [[ $SOURCE =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || exit 64
  tag=$SOURCE
fi
case "$PROJECT" in
  kserver|kmanager) repo=kaoyan_${PROJECT#k} ;;
  server|manager|client|website|aistudio) repo=tutor_${PROJECT} ;;
  *) exit 64 ;;
esac
image="$registry/mingdeng/$repo:$tag"
dir=$(mktemp -d)
export DOCKER_CONFIG="$dir"
trap 'rm -rf "$dir"' EXIT
printf '%s' "$PASSWORD" | docker login "$registry" -u "$USERNAME" --password-stdin >/dev/null
unset USERNAME PASSWORD

# Reuse a prior successful push only for the exact source revision.
if docker buildx imagetools inspect "$image" >"$dir/meta" 2>"$dir/error"; then
  digest=$(awk '/^Digest:/ {print $2; exit}' "$dir/meta")
elif grep -Eiq 'not found|manifest unknown|404' "$dir/error"; then
  docker tag "mingdeng/$repo:$SOURCE" "$image"
  for limit in 180 300 600; do
    if timeout --kill-after=15s "$limit" docker push "$image" >"$dir/push" 2>&1; then break; fi
    [[ $limit -lt 600 ]] || { echo "Image push failed after retries"; exit 1; }
    sleep 10
  done
  digest=$(awk '{for(i=1;i<NF;i++) if($i=="digest:") print $(i+1)}' "$dir/push" | tail -1)
else
  exit 1
fi
[[ $digest =~ ^sha256:[0-9a-f]{64}$ ]] || exit 1
revision=$(docker buildx imagetools inspect "${image%:*}@$digest" --format '{{json .Image}}' | jq -r '.config.Labels["org.opencontainers.image.revision"]')
[[ $revision == "$(git -C src rev-parse HEAD)" ]] || { echo "Image revision mismatch"; exit 1; }
echo "digest=$digest" >> "$GITHUB_OUTPUT"
