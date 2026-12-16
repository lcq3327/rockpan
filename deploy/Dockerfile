# 多阶段纯静态无头核心镜像（含内嵌前端静态产物；默认仅监听容器内 127.0.0.1 回环，遵循 D-013 安全基线）
FROM node:22-alpine AS ui-builder

RUN corepack enable
WORKDIR /src/ui
COPY ui/package.json ui/pnpm-lock.yaml ui/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile

COPY ui/ ./
RUN pnpm build

FROM golang:1.26-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/openlist ./third_party/openlist
RUN go mod download

COPY . .
COPY --from=ui-builder /src/ui/dist ./ui/dist

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
      -ldflags="-s -w -X github.com/lcq3327/rockpan/core/version.Version=${VERSION} -X github.com/lcq3327/rockpan/core/version.Commit=${COMMIT} -X github.com/lcq3327/rockpan/core/version.BuildTime=${BUILD_TIME}" \
      -o /out/rockpan-core ./cmd/rockpan-core

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata fuse3 \
    && mkdir -p /data /mnt/rockpan \
    && chmod 0700 /data

COPY --from=builder /out/rockpan-core /usr/local/bin/rockpan-core

VOLUME ["/data"]
EXPOSE 8731

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD ["/usr/local/bin/rockpan-core", "--smoke-test", "--gw-addr", "127.0.0.1:0", "--api-addr", "127.0.0.1:0", "--data-dir", "/tmp/rp-health"]

ENTRYPOINT ["/usr/local/bin/rockpan-core"]
CMD ["--data-dir", "/data", "--gw-addr", "127.0.0.1:8730", "--api-addr", "127.0.0.1:8731", "--cleanup-stale"]
