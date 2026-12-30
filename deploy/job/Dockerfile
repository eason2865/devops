# Shared CI toolchain. Application containers remain independent of these tools.
FROM alpine:3.24.4
RUN apk add --no-cache ca-certificates chromium make nodejs npm python3 && ln -s /usr/bin/chromium /usr/bin/devops-chrome
RUN npm install -g pnpm@11.25.0 playwright@1.62.1 --no-audit --no-fund
RUN apk add --no-cache bash && mkdir -p /opt/google/chrome && ln -s /usr/bin/devops-chrome /opt/google/chrome/chrome
ARG TARGETARCH
RUN case "$TARGETARCH" in \
      amd64) sum=ecbadb99091a3f46e31f5f934b068b1864eafa7995211b39eaddf76996045fe5 ;; \
      arm64) sum=94f3e30b8e374bc285e7dadc11e0865726b9bc6e85b841ccceaabc0214c6b7c8 ;; \
      *) exit 1 ;; \
    esac && wget -q -O /tmp/go.tgz "https://dl.google.com/go/go1.27.2.linux-${TARGETARCH}.tar.gz" && \
    echo "$sum  /tmp/go.tgz" | sha256sum -c - && tar -C /usr/local -xzf /tmp/go.tgz && rm /tmp/go.tgz
ENV PATH="/usr/local/go/bin:${PATH}" NODE_PATH="/usr/local/lib/node_modules:/usr/lib/node_modules" GOTOOLCHAIN=local
WORKDIR /opt/devops
COPY backend/go.mod backend/go.sum ./
RUN GOMODCACHE=/opt/cache/go go mod download
COPY frontend/package.json frontend/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile --ignore-scripts --store-dir=/opt/cache/pnpm && rm -rf node_modules
RUN mkdir /opt/cache/.cache && cp -R /root/.cache/pnpm /opt/cache/.cache/pnpm
ENV GOMODCACHE=/work/go GOPROXY=off PNPM_CONFIG_STORE_DIR=/work/pnpm PNPM_CONFIG_OFFLINE=true
COPY deploy/job/task.py deploy/job/pipeline.py deploy/job/coverage_report.py ./
USER 10001:10001
