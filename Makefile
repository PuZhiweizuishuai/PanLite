# PanLite Makefile（docs/08 §2.2）
# 说明：Windows 开发机若未安装 make，可直接使用对应目录下的 pnpm / go 命令。

SHELL := /bin/sh
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -X panlite/internal/version.Version=$(VERSION) -X panlite/internal/version.Commit=$(COMMIT) -X panlite/internal/version.BuildTime=$(BUILD_TIME)

.PHONY: dev build-web build run test lint fmt vet tidy clean docker

## dev: 同时启动后端 air 热重载与前端 Vite dev（前端代理 /api → :8080）
dev:
	cd backend && air & cd web && pnpm dev

## build-web: 构建前端产物到 backend/web/dist（含 Vditor 自托管资源复制）
build-web:
	cd web && pnpm install --frozen-lockfile && pnpm build

## build: 构建单二进制（内嵌前端，CGO_ENABLED=0）
build: build-web
	cd backend && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w $(LDFLAGS)" -o bin/panlite ./cmd/panlite

## run: 直接运行后端（读取 backend/config.yml，自动迁移）
run:
	cd backend && go run ./cmd/panlite

## test: 后端单元测试 + 前端 Vitest
test:
	cd backend && go test ./...
	cd web && pnpm test

## lint: golangci-lint + ESLint
lint:
	cd backend && golangci-lint run
	cd web && pnpm lint

## fmt: gofmt + Prettier
fmt:
	cd backend && gofmt -w .
	cd web && pnpm format

## vet: go vet
vet:
	cd backend && go vet ./...

## tidy: 整理 Go 依赖
tidy:
	cd backend && go mod tidy

## clean: 清理构建与生成产物
clean:
	rm -rf backend/bin backend/data backend/tmp backend/web/dist web/dist web/public/vditor web/coverage

## docker: 构建生产镜像
docker:
	docker build -t panlite:$(VERSION) .