# syntax=docker/dockerfile:1.7

FROM node:22-alpine AS frontend-build
RUN corepack enable
WORKDIR /app/frontend
COPY frontend/package.json frontend/pnpm-lock.yaml ./
RUN PNPM_CONFIG_STRICT_DEP_BUILDS=false pnpm install --frozen-lockfile
COPY frontend/ ./
RUN pnpm build

FROM golang:1.26-alpine AS go-build
ARG VERSION=dev
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/ ./web/
COPY --from=frontend-build /app/web/dist/ ./web/dist/
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X github.com/Redstonexs/xgzx-score/internal/config.Version=${VERSION}" -o /xgzx-score ./cmd/server

FROM alpine:3.21 AS runtime
RUN apk add --no-cache ca-certificates tzdata \
    && mkdir -p /app/data/uploads
ENV TZ=Asia/Shanghai \
    LISTEN_ADDR=:8080 \
    DB_DRIVER=sqlite \
    DB_DSN=/app/data/score.db \
    UPLOAD_DIR=/app/data/uploads

WORKDIR /app
COPY --from=go-build /xgzx-score /app/xgzx-score

EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/api/health >/dev/null || exit 1

ENTRYPOINT ["/app/xgzx-score"]
