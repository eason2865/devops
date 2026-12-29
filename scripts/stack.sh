#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p .local/secrets
chmod 700 .local .local/secrets
export RUN_UID=$(id -u)
export RELEASE=bootstrap
if [[ -s .local/release ]]; then RELEASE=$(cat .local/release); fi
dc() { docker compose -p devops -f compose.yaml "$@"; }
prepare() {
  for image in $(dc config --images | grep '@sha256:' | sort -u); do
    docker image inspect "$image" >/dev/null 2>&1 || docker pull "$image"
  done
  if [[ ! -f .local/secrets/db ]]; then
    if docker volume inspect devops_data >/dev/null 2>&1; then echo "Existing volume: restore original secrets"; exit 1; fi
    for name in api worker admin maintainer developer tester db; do
      (umask 077; set -C; openssl rand -hex 32 > ".local/secrets/$name")
    done
  fi
  for name in db api worker admin maintainer developer tester; do
    test -s ".local/secrets/$name" || { echo "Restore missing secret $name"; exit 1; }
  done
}
ready() {
  for ((i=0;i<60;i++)); do
    if curl -fsS --max-time 2 http://127.0.0.1:18180/readyz >/dev/null 2>&1 &&
       dc ps --status running --services | grep -qx worker; then return; fi
    sleep 1
  done
  dc ps -a; return 1
}
deploy() {
  local old=$RELEASE
  RELEASE=$1
  if [[ "$old" != bootstrap && "$old" != "$RELEASE" ]]; then printf '%s\n' "$old" >.local/previous; fi
  dc up -d --pull never
  ready
  printf '%s\n' "$RELEASE" >.local/release.tmp
  mv .local/release.tmp .local/release
}
case "${1:-up}" in
  init) prepare; dc up --pull never -d db; dc run --rm init ;;
  up)
    prepare
    # BuildKit may contact the registry even with --pull=false for a digest.
    base=$(sed -n 's/^ARG NGINX_BASE=//p' Dockerfile)
    docker tag "$base" devops-nginx:"${base##*:}"
    (cd web; pnpm install --frozen-lockfile; VITE_LOCAL_DEMO=false pnpm build)
    if grep -Eq 'dev/(accounts|login)' web/dist/assets/*.js; then echo 'Unsafe console bundle'; exit 1; fi
    case "$(docker info --format '{{.Architecture}}')" in
      arm64|aarch64) arch=arm64;; x86_64|amd64) arch=amd64;; *) exit 2;;
    esac
    artifacts=$(mktemp -d .local/build.XXXXXXXX)
    CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -o "$artifacts/devops" .
    cp deploy/web.conf "$artifacts/"
    cp -R web/dist "$artifacts/"
    tag=$(date -u '+%Y%m%d%H%M%S')-$(openssl rand -hex 3)
    for target in runtime gateway; do
      image=devops-runtime
      if [[ $target == gateway ]]; then image=devops-web; fi
      docker build --build-arg NGINX_BASE="devops-nginx:${base##*:}" --pull=false -f Dockerfile --target "$target" -t "$image:$tag" "$artifacts"
    done
    deploy "$tag"
    dc ps
    ;;
  rollback) prepare; deploy "$(cat .local/previous)" ;;
  down) dc down ;;
  status) dc ps -a ;;
  compose) shift; dc "$@" ;;
  *) echo 'usage: scripts/stack.sh up|init|status|rollback|down|compose ...' >&2; exit 2 ;;
esac
