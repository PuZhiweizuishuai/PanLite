# PanLite

轻量级、可自托管的多用户私有网盘。介于 Cloudreve 的「轻」与 Nextcloud 的「全」之间：单二进制部署、默认 SQLite 开箱即用，文件**不加密、不改内容**（存原始字节），保留虚拟目录树与去重 / 秒传；前端 Vue 3 + JavaScript + DaisyUI，预览复用 Vditor 与浏览器原生能力。

完整设计见 [docs/](./docs/README.md)。

## 当前进度



* **M0・基础设施 ✅ 已完成**：Go 1.25 + Gin + Viper + GORM（纯 Go SQLite，可切 MySQL/PostgreSQL）+ golang-migrate 自动迁移 + slog + 统一响应 / 错误码 + `/healthz`；Vite + Vue 3 + JavaScript + Pinia + Router + Tailwind CSS 4 + DaisyUI 5 前端脚手架；Vditor 资源自托管；前端 embed 单二进制；Makefile / CI / Docker 骨架。

* **M1\~M5 ✅ 已完成**：账户与 RBAC / 配额、文件管理（上传 / 下载 / 回收站 / 标签 / 搜索 / 预览）、分享与便签、隐私空间访问门禁、全局 / 个人多存储（本地 / S3 / OpenList）；详见 [docs/09-路线图与参考项目.md](./docs/09-路线图与参考项目.md)。M6 及之后待开发。

## 目录结构



```
PanLite/
├── backend/          # Go 后端（cmd/panlite、internal/、migrations/、web/dist embed 挂载点）
├── web/              # 前端（Vite + Vue 3 + JavaScript + DaisyUI；含 package.json、pnpm-lock.yaml、node_modules 与 scripts/）
├── docs/             # 开发文档（需求 / 架构 / 数据库 / API / UI / 存储 / 安全 / 部署 / 路线图）
├── .github/workflows # CI
├── .husky/           # Git 钩子（调用 web/ 中的 commitlint 与 lint-staged）
├── Dockerfile / docker-compose.yml
└── Makefile / build.py
```

## 快速开始

前置：Go 1.26+、Node 22+、pnpm 9+（可用 `corepack enable pnpm` 启用）。



```
# 1) 安装前端依赖（统一在 web/ 下管理；同时通过 prepare 安装 Git 钩子）
cd web
pnpm install

# 2) 一条命令同时启动后端（:8080）与前端 dev（:5173，Vite 代理 /api、/healthz、/dl → :8080）
pnpm dev:all
# 打开 http://localhost:5173 ，页面「后端连通性」卡片会显示 healthz 结果

# 也可分别启动：
# cd backend && go run ./cmd/panlite
# cd web && pnpm dev
```

### 构建单二进制（前端 embed）



```
# 在仓库根目录（需 make；Windows 可按 Makefile 逐步执行命令）
make build        # 等价于 cd web && pnpm build && cd ../backend && CGO_ENABLED=0 go build -o bin/panlite ./cmd/panlite
./backend/bin/panlite -config backend/config.yml
```

### 跨平台构建（Python 脚本，推荐）

仓库根目录 `build.py` 仅使用 Python 标准库，一条命令构建前端并交叉编译 Windows x64、Linux x64、Linux ARM64 三个平台的单二进制，版本号取自 `web/package.json`（可用 `--version` 覆盖），同时写入文件名、`-version` 输出与 `dist/BUILD-INFO.json`，并生成 `dist/SHA256SUMS`：



```
python build.py                                 # 构建前端 + 三平台可执行文件 → dist/
python build.py --skip-web                      # 复用已有 backend/web/dist，仅交叉编译
python build.py --skip-web --target linux-x64   # 仅编译指定平台后端
python build.py --skip-web -t windows-x64 -t linux-x64
python build.py --skip-web --target windows-x64,linux-arm64
python build.py --version 0.2.0                 # 指定版本号
python build.py --clean                         # 先清空 dist/ 再构建
```

产物：`dist/panlite-v0.1.0-windows-x64.exe`、`dist/panlite-v0.1.0-linux-x64`、`dist/panlite-v0.1.0-linux-arm64`。Windows 下可直接运行 `dist\panlite-v0.1.0-windows-x64.exe -version` 查看内嵌版本号。

`-t/--target` 可选值为 `windows-x64`、`linux-x64`、`linux-arm64`、`all`（默认全部），可重复指定或用逗号分隔。仅构建部分平台时，`SHA256SUMS` 与 `BUILD-INFO.json` 会保留 `dist/` 中同版本其他平台已有记录，并更新所选平台的校验和。

> 前端构建产物输出到 
>
> `backend/web/dist`
>
> ，被 
>
> `backend/web/embed.go`
>
>  通过 
>
> `embed.FS`
>
>  内嵌；因此首次 
>
> `go build`
>
>  / 
>
> `go test`
>
>  前需先构建前端（CI 与 
>
> `make build`
>
>  已按此顺序执行）。

### 配置

`backend/config.yml` 为默认配置；环境变量前缀 `PANLITE`，层级用 `_` 连接（如 `PANLITE_DATABASE_DRIVER=postgres`、`PANLITE_AUTH_JWT_SECRET=...`）。容器 / 单二进制在无 `config.yml` 时可使用内置默认值启动。配置项说明见 [08 - 配置部署与开发规范](./docs/08-配置部署与开发规范.md)。

## 规范与测试



* 提交信息遵循 Conventional Commits（commitlint + husky + lint-staged；依赖与配置统一在 `web/`，根目录 `.husky/` 钩子通过 `pnpm --dir web` 调用）。

* 前端：`cd web && pnpm lint && pnpm format:check && pnpm test`

* 后端：`cd backend && go build ./... && go test ./... && go vet ./...`