#!/usr/bin/env bash
# Build one immutable image. Only the selected toolchain is required.
set -euo pipefail
cd "$(dirname "$0")/.."
service=${1:?expected frontend, backend or job}
tag=${2:?expected image tag}
image="devops-$service:$tag"
if docker image inspect "$image" >/dev/null 2>&1; then
  echo "Refusing to overwrite $image" >&2
  exit 1
fi
context=$(mktemp -d)
trap 'python3 -c "import shutil,sys; shutil.rmtree(sys.argv[1])" "$context"' EXIT
case "$service" in
  job)
    docker build -f deploy/job/Dockerfile -t "$image" .
    ;;
  frontend)
    (cd frontend && pnpm install --frozen-lockfile && pnpm build)
    if grep -Eq 'dev/(accounts|login)' frontend/dist/assets/*.js; then
      echo "Development login in production bundle" >&2
      exit 1
    fi
    base=$(sed -n 's/^ARG NGINX_BASE=//p' frontend/Dockerfile)
    docker image inspect "$base" >/dev/null 2>&1 || docker pull "$base"
    docker tag "$base" "devops-nginx:${base##*:}"
    cp frontend/nginx.conf "$context/"
    cp -R frontend/dist "$context/"
    chmod -R a+rX "$context/dist" "$context/nginx.conf"
    docker build --build-arg NGINX_BASE="devops-nginx:${base##*:}" --pull=false -f frontend/Dockerfile -t "$image" "$context"
    ;;
  backend)
    case "$(docker info --format '{{.Architecture}}')" in
      arm64|aarch64) arch=arm64;; x86_64|amd64) arch=amd64;; *) exit 2;;
    esac
    CGO_ENABLED=0 GOOS=linux GOARCH=$arch go -C backend build -trimpath -buildvcs=false -o "$context/devops" ./cmd/devops
    docker build -f backend/Dockerfile -t "$image" "$context"
    ;;
  *) echo "Unknown component" >&2; exit 2;;
esac
