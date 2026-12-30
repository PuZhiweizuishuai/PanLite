# syntax=docker/dockerfile:1
# PanLite 多阶段构建（docs/08 §4.1）：前端产物 embed 进 Go 单二进制，最终镜像仅 alpine + 二进制

FROM node:22-alpine AS web
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ .
RUN pnpm build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ .
COPY --from=web /src/backend/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/panlite ./cmd/panlite

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /out/panlite /app/panlite
COPY ipdata /app/ipdata
WORKDIR /app
EXPOSE 8080
VOLUME /app/data
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz > /dev/null || exit 1
ENTRYPOINT ["/app/panlite"]