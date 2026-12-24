#!/usr/bin/env bash
set -euo pipefail
cd src
case "$PROJECT" in
  kserver|kmanager)
    image="mingdeng/kaoyan_${PROJECT#k}:$SOURCE"
    task setup
    if [[ $PROJECT == kserver ]]; then
      test ! -e configs/config.yaml
      task vet
    else
      task test
    fi
    task image IMAGE="$image"
    docker image inspect "$image" >/dev/null
    exit 0 ;;
  manager)
    flutter build web --release
    files=(build/web scripts/nginx.conf) ;;
  server)
    go vet ./...
    make build GIT_TAG="$SOURCE"
    files=(dist/tutor-server) ;;
  client|website|aistudio)
    pnpm install --frozen-lockfile
    if [[ "$PROJECT" == client ]]; then
      pnpm run build:h5
      files=(dist/build/h5 scripts/nginx.conf)
    else
      pnpm run build
      files=(dist scripts/nginx.conf)
    fi ;;
  *) exit 1 ;;
esac
context=$(mktemp -d)
trap 'rm -rf "$context"' EXIT
cp -r --parents Dockerfile "${files[@]}" "$context/"
docker build --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" -t "mingdeng/tutor_${PROJECT}:$SOURCE" "$context"
docker image inspect "mingdeng/tutor_${PROJECT}:$SOURCE" >/dev/null
