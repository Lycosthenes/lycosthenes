# ==============================================================================
# Stage 1: Build Vue 3 + Vite Frontend
# ==============================================================================
FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend-builder

WORKDIR /src/frontend
RUN corepack enable && corepack prepare pnpm@10 --activate

COPY frontend/package.json frontend/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile

COPY frontend/ ./
RUN pnpm build

# ==============================================================================
# Stage 2: Build Go Backend Binaries (Pure Go, CGO_ENABLED=0, Cross-Compile)
# ==============================================================================
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS backend-builder

ARG TARGETOS=linux
ARG TARGETARCH

WORKDIR /src/backend
RUN apk add --no-cache git ca-certificates

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/ ./
RUN GOGC=20 GOMEMLIMIT=512MiB CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -p 1 -trimpath -ldflags="-s -w" -o /out/server ./cmd/server \
 && GOGC=20 GOMEMLIMIT=512MiB CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -p 1 -trimpath -ldflags="-s -w" -o /out/daily-sync ./cmd/daily-sync \
 && GOGC=20 GOMEMLIMIT=512MiB CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -p 1 -trimpath -ldflags="-s -w" -o /out/history-sync ./cmd/history-sync

# ==============================================================================
# Stage 3: Minimal Production Runtime
# ==============================================================================
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata wget \
 && mkdir -p /app/dist /data/cache /data/covers /data/unconfirmed_thumbs

WORKDIR /app

COPY --from=backend-builder /out/server /app/server
COPY --from=backend-builder /out/daily-sync /app/daily-sync
COPY --from=backend-builder /out/history-sync /app/history-sync
COPY --from=frontend-builder /src/frontend/dist /app/dist

# 仅固化容器内固定路径与运行期默认参数；业务/AI/告警配置统一在管理后台热配置，密钥走 .env
ENV TZ=Asia/Shanghai \
    GIN_MODE=release \
    GOGC=50 \
    GOMEMLIMIT=384MiB \
    PORT=213 \
    ADMIN_PORT=214 \
    ADMIN_BIND_HOST=0.0.0.0 \
    DATA_DIR=/data \
    SQLITE_PATH=/data/biliup_clip.db \
    CACHE_DIR=/data/cache \
    STATIC_DIST_DIR=/app/dist

EXPOSE 213 214
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD wget -qO- http://127.0.0.1:213/api/v1/health >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/app/server"]
