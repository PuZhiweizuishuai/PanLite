# PanLite 开发文档

> 轻量级、可自托管的多用户私有网盘。介于 Cloudreve 的「轻」与 Nextcloud 的「全」之间：
> 单二进制部署、默认 SQLite 开箱即用，具备 RBAC、配额、多存储后端、隐私空间（独立密码门禁）、Markdown 便签与文件分享等能力。
> **设计取向：极简、低占用、易迁移——文件不加密、不改内容（存原始字节），保留虚拟目录树与去重/秒传；前端用 DaisyUI + JavaScript，预览复用 Vditor 与浏览器原生能力。**

## 技术栈速览

| 层 | 选型 |
|---|---|
| 后端 | Go 1.26+ / Gin / GORM / Viper(YAML) / Casbin(RBAC) / JWT |
| 数据库 | SQLite（默认，纯 Go 驱动免 CGO）/ MySQL 8 / PostgreSQL 14+ |
| 前端 | Vue 3.5+ / **JavaScript** / Vite / Pinia / Vue Router / **DaisyUI + Tailwind CSS** |
| 编辑器 / 阅读器 | Vditor（Markdown 便签编辑 + 文本/代码/MD 阅读，三模式） |
| 预览 | 图片/音视频原生标签、PDF 浏览器原生、文本/代码/MD 用 Vditor；图片缩略图可选（默认关闭，后台异步 ≤50KB，视频封面预留标记与扩展点）；**暂不做 Office** |
| 存储 | 本地（默认）/ S3 兼容 / OpenList / WebDAV（个人挂载）；VFS + 内容寻址，**去重 / 秒传**，文件**不加密、不改内容** |
| 部署 | 单二进制（前端 embed 内嵌）/ Docker / Docker Compose |

## 文档索引（建议按序阅读）

| 文档 | 内容 | 适合阶段 |
|---|---|---|
| [01-需求规格](./01-需求规格.md) | 产品定位、角色、逐模块功能细化与验收标准、优先级 | 立项 / 全程对照 |
| [02-技术选型与架构](./02-技术选型与架构.md) | 每项选型理由与备选对比、系统架构、前后端目录、关键决策 | 搭脚手架前 |
| [03-数据库设计](./03-数据库设计.md) | ER 图、全部表结构、索引、多数据库兼容、迁移与初始化 | 写 model 前 |
| [04-API设计](./04-API设计.md) | REST 规范、错误码、全部端点、关键流程时序 | 前后端联调 |
| [05-前端与UI设计](./05-前端与UI设计.md) | Nextcloud 风格布局、DaisyUI 组件、路由、状态、Vditor 集成 | 写页面前 |
| [06-存储与文件系统设计](./06-存储与文件系统设计.md) | 内容寻址存储（去重/秒传）、驱动接口、本地/S3/OpenList/WebDAV、上传下载管线 | 写存储层前 |
| [07-安全与隐私空间](./07-安全与隐私空间.md) | 威胁模型、认证、RBAC、隐私空间门禁、分享与 Web 安全 | 贯穿全程 |
| [08-配置部署与开发规范](./08-配置部署与开发规范.md) | config.yml、Docker、反代、备份、代码/Git/测试规范、CI | 开发 / 上线 |
| [09-路线图与参考项目](./09-路线图与参考项目.md) | 里程碑与验收、风险、开源项目借鉴清单、术语表 | 排期 / 卡壳时 |
| [10-缩略图与视频封面扩展](./10-缩略图与视频封面扩展.md) | 缩略图开关、数据字段、同目录存储、异步任务流程、签名接口、视频封面预留扩展点 | 缩略图 / 媒体预览扩展 |
| [11-分页组件设计与用法](./11-分页组件设计与用法.md) | AppPagination 统一分页：旧实现问题根源、固定槽位设计、Props / 事件、用法示例、全站接入清单与迁移 | 前端分页开发 / 复用 |
| [12-即时聊天功能可行性分析](./12-即时聊天功能可行性分析.md) | 类 Nextcloud Talk 聊天（文本 / 文件 / 语音 / 视频）可行性结论、技术难点、WebSocket / WebRTC / TURN / SFU 选型、分阶段实施设计（M8~M10） | 聊天功能立项 / 实施 |
| [13-离线下载设计与使用](./13-离线下载设计与使用.md) | 参考 Cloudreve 配合 aria2 / qBittorrent 的离线下载：架构与数据表、下载器适配与配置示例、独立权限、传输列表融合、接口错误码、安全与限额、测试 | 离线下载配置 / 使用 / 维护 |
| [14-直链分享设计与使用](./14-直链分享设计与使用.md) | 对象存储风格直链分享：独立权限 `share:direct` 与管理后台开关、直链接口与响应头口径、代码索引、安全设计（内联白名单 / 强制附件 / 全局熔断）、前端交互、测试与限制 | 直链分享配置 / 使用 / 维护 |

## 当前仓库状态（M6 · 管理后台与安全加固 + 异步缩略图已完成 ✅，2026-12-30）

```
PanLite/
├── backend/            # Go 1.26 后端：cmd/panlite、internal/{config,logging,version,auth,model,repository,service,handler,server,pkg}、
│                       # internal/storage/{local,s3,openlist}、migrations/（三方言 SQL embed，000001_init … 000009_storage_allocation）、web/dist（embed 挂载点）
├── web/                # Vite 7 + Vue 3（JavaScript）+ Pinia + Vue Router + Tailwind CSS 4 + DaisyUI 5
│                       # package.json / pnpm-lock.yaml / node_modules / scripts / .commitlintrc.json
│                       # src/{api,stores,layouts,views,components/{common,file,note,share,privacy,storage,preview,upload,settings,admin},router}；Vditor 自托管
├── docs/               # 本套开发文档
├── .github/workflows/  # CI（前端 lint/test/build → 后端 build/test/vet）
├── .husky/             # pre-commit（lint-staged）、commit-msg（commitlint），调用 web/ 内工具
├── Makefile / Dockerfile / docker-compose.yml / build.py
└── README.md
```

- M0 已具备：Viper 配置（`backend/config.yml`，`PANLITE_` 环境变量覆盖）、GORM + 纯 Go SQLite（WAL）、golang-migrate 自动迁移、slog 日志、统一响应 / 错误码、`/healthz` 与 `/api/v1/healthz`、前端 embed 单二进制（SPA fallback）、Vditor 自托管资源。
- M1 已具备：Argon2id + JWT access / httpOnly refresh Cookie 轮换、注册四模式、登录失败锁定、Casbin RBAC（4 个内置角色 + 14 项权限）、个人资料 / canvas 头像裁剪 / 偏好 / 改密 / 会话管理、配额查询与设置、管理后台用户与角色权限矩阵；前端含 `/login`、`/settings/:tab?`、`/admin/:section?` 与登录 / 权限 / 强制改密守卫。
- M2 已具备（后端）：本地存储驱动（内容寻址、原始字节、原子落盘）、VFS 元数据、文件夹 / 文件 CRUD / 移动 / 复制 / 重命名（纯元数据）、列表 / 树 / 分页、回收站（引用计数与彻底删除）、分片上传 + 断点续传 + 秒传 / 去重 + 配额校验、下载（Range）/ 异步与流式 ZIP、进程内 worker pool（`zip` / `purge_trash` / `clean_uploads` / `recompute_quota`）；前端文件管理页面已在 M3 接入。
- M3 已具备（后端 + 前端界面）：用户标签（创建 / 编辑 / 删除 / 文件打标签 / 跨目录筛选）、备注、收藏、最近使用、文件夹封面（仅目录内图片，网格原图展示）、全局搜索（名称 / 备注 / 标签）、详情侧栏、右键菜单 / 快捷键 / 拖拽、列表与网格视图、分页、回收站页面、上传管理器（秒传 / 分片 / 断点 / 暂停 / 取消 / 重试）与预览（图片灯箱缩放旋转翻页、音视频 / PDF 原生、文本 / 代码 / Markdown 经 Vditor 高亮渲染，签名内联预览链接 10 分钟有效）；新上传落盘的物理对象文件名保留清洗后的扩展名（如 `{sha256}.jpg`），同内容去重复用首次落盘对象键，历史无后缀对象保持兼容。
- M4 已具备（后端 + 前端界面）：迁移 `000005_shares_notes`（`shares` / `share_targets` / `share_access_logs` / `notes` / `note_tags`，便签 `content` 与 `content_plain` 为 `LONGTEXT` 口径）、公开分享与站内共享（密码 Argon2id、有效期、最大下载次数原子占用、预览 / 下载开关、取消即时失效、访问日志与审计、公开分组 IP 限流 20 次/秒）、内部分享 ACL（用户 / 角色目标，`GET /shares/targets` 候选列表，`view/edit` 当前均为只读访问）、公开落地页 `/s/:token`（密码门禁、2 小时 `X-Share-Token`、文件夹浏览 / 预览 / 下载 / 批量 ZIP、失效友好页）；便签（CRUD、搜索摘要、置顶、颜色、标签、回收站 / 恢复 / 彻底删除、导出 MD / HTML / PDF 打印版、附件上传至「便签附件」系统目录与稳定签名访问），前端 `FileBrowser` 右键 / `DetailsPanel` 新增「分享」入口，侧栏启用「共享 ▸ 我分享的 / 共享给我」与「便签」，`/notes` 为左列表 + Vditor 即时渲染编辑器（自托管 `/vditor`、1.5s 防抖自动保存与串行保存队列、localStorage 草稿恢复与 `beforeunload` 提示、附件插入、导出、回收站）；前端新增 `api/shares.js`、`api/notes.js`、`stores/shares.js`、`stores/notes.js`、`components/share/*`、`components/note/*`、`ShareLayout.vue`、`SharePage.vue`、`SharesView.vue`、`SharedWithMeView.vue`、`NotesView.vue` 与 `stores/notes.test.js`。
- M5 已具备（后端 + 前端界面）：迁移 `000006_privacy_storage`（`privacy_folders` 表 + `storage_policies.owner_id` 列）；隐私空间门禁（独立 Argon2id 隐私密码、`uid:folder:version:iat:exp.HMAC` 解锁令牌 `X-Privacy-Token`、15 分钟滑动续期与 2 小时最大会话、连续失败 5 次指数退避冷却、手动上锁 / 改密 / 管理员重置使旧令牌失效）；文件列表 / 树 / 详情 / 内容 / 预览 / 下载 / 修改 / 删除 / 移动 / 复制 / 上传 / 回收站 / 搜索 / 收藏 / 最近 / 标签视图全链路接入隐私门禁，隐私子树禁止分享（设置时撤销进行中分享）；S3 驱动（minio-go v7.0.94，Put/Get/Delete/Stat/Copy/预签名/15 分钟直链/Test，未实现客户端分片直传 Multipart）；OpenList 驱动（base_url + token 或账号密码登录缓存、mkdir 递归、fs/put·get·remove·copy·list、raw_url 跳转下载）；管理员全局存储（local / s3 / openlist）与用户个人存储（s3 / openlist）CRUD、连通性测试、默认存储设置与密钥脱敏；前端新增 `/privacy` 隐私空间页（解锁 / 上锁 / 改密 / 解除 / 管理员重置 / 自动上锁倒计时）、`components/privacy/*`、`components/storage/StorageFormModal.vue`、`components/settings/StorageSettingsPanel.vue`（个人设置「存储配置」）、`components/admin/StorageAdminPanel.vue`（管理后台「存储策略」），`api/http.js` 注入并滑动刷新 `X-Privacy-Token`，文件区支持锁定隐私根解锁进入与右键 / 详情「设为隐私空间」，新增 `api/privacyToken.js`、`stores/privacy.js` 与 `api/privacyToken.test.js`。
- M6 已具备（后端 + 前端界面）：管理后台仪表盘 / 系统设置 / 审计日志（含 CSV 导出）/ 登录日志 / 任务中心（`GET|PUT /admin/settings` 等端点 + `DashboardAdminPanel` / `SettingsAdminPanel` / `AuditAdminPanel` / `TaskAdminPanel` 四个新面板，AdminView 扩为 7 分区）；热生效设置体系（`SettingService`，新增 `auth.register_mode` / `auth.invite_codes` / `share.default_expire_days` / `share.max_downloads` 等键，接入注册、分享、回收站清理与密码策略）；TOTP 两步验证（RFC 6238 自研、secret AES-GCM 加密落库，`/users/me/2fa/setup|enable|disable`，登录 401 `10004` 触发前端动态码输入）；全局安全响应头中间件（nosniff / X-Frame-Options / Referrer-Policy / Permissions-Policy / 非 API 路径 CSP）；存储策略与 TOTP 密钥可选 AES-256-GCM 加密（`internal/pkg/cryptoutil`，`security.master_key`，历史明文兼容）；备份脚本 `scripts/backup.sh`；隐私边界用户提示（设为隐私空间对话框与隐私空间页明示「文件未加密、仅门禁」）。
- 异步缩略图更新（2026-12-30）：迁移 `000007_thumbnails` / `000008_thumbnail_status`（`files.thumbnail_key`、`files.thumbnail_status`）；系统设置 `storage.thumbnail_enabled`（`thumbnail_enabled`，默认关闭、热生效）；开启后新上传 / 秒传的图片登记 `pending` 并入队 `thumbnail` 后台任务，异步生成最大边 320px、≤50KB 的 JPEG 缩略图，与源对象同目录保存为 `{stem}.thumb.jpg`（失败置 `failed` 不影响上传，彻底删除同步清理）；新增 `GET /api/v1/files/thumbnails?ids=` 批量签名地址与 `GET /api/v1/thumbnail/:id` 签名缩略图；`FileDTO` 新增 `has_thumbnail` / `thumbnail_status` / `thumbnail_kind`（视频文件预留 `thumbnail_kind=video` 与封面扩展点）；前端网格视图按 `has_thumbnail` 批量加载缩略图、无缩略图回退类型图标，管理后台设置面板新增开关、任务中心新增「缩略图生成」筛选；详见 [10-缩略图与视频封面扩展](./10-缩略图与视频封面扩展.md)。
- 存储池显示与系统级分配更新（2026-12-30）：迁移 `000009_storage_allocation`（`storage_policies.priority` 与索引、`users.default_policy_id` 全局池回退为 `0`、全局池配额归并到系统配额键 `policy_id=0`）；管理后台存储池列表展示本地真实磁盘剩余空间（`CapacityReporter`，Windows 用 `GetDiskFreeSpaceEx` / Unix 用 `statfs`）与容量上限，支持设置分配顺序 `priority` 与分配策略 `storage.allocation_strategy`（默认 `fill_first`：按 `priority ASC, id ASC` 填满当前池后切换下一个；可选 `most_available`）；普通用户仅能看到本人个人存储与「系统分配空间」汇总，不再暴露管理员全局存储池；新增配置 `storage.min_free_bytes`，所有全局池均满时上传返回 HTTP 507 / `80005`；前端同步更新管理后台存储策略 / 存储表单 / 个人存储设置 / 配额面板 / 仪表盘，详见 [04](./04-API设计.md)、[06](./06-存储与文件系统设计.md)、[03](./03-数据库设计.md)、[05](./05-前端与UI设计.md)、[08](./08-配置部署与开发规范.md)。
- 分页组件统一重构（2026-12-30）：新增 `web/src/components/common/AppPagination.vue`——固定 7 槽位页码窗口 + 槽位下标 key（修复偶发点击页码不翻页）、移除横向滚动容器（修复滚动条闪现）、新增跳转到指定页、`compact` 窄容器模式与 `disabled` 加载禁用，ghost + primary 样式对齐全站亮 / 暗主题；全站 10 个文件 11 处分页统一替换（文件浏览器 / 挂载空间 / 我分享的 / 分享浏览 / 访问日志弹窗 / 便签列表 / 后台用户 / 任务中心 / 邀请码 / 审计日志 ×2），旧 `file/PaginationBar.vue` 删除；新增 10 个单元测试（全套 66 个通过）并完成真实页面验证，详见 [11-分页组件设计与用法](./11-分页组件设计与用法.md)。
- 即时聊天修复与增强（2026-12-30）：修复头像不显示（聊天各 DTO 头像字段误输出 `users.avatar` 原始文件键，统一改为 `avatarURL(u)` 输出 `/api/v1/avatars/:id?v=`）；修复开发环境消息不实时（`vite.config.js` 的 `/api` 代理缺 `ws: true`，WebSocket 升级无法经 5173 转发，直连 8080 正常）；WS 上行 `message.send` 补齐 `chat:write` 权限校验（与 REST 等价，只读用户越权返回 30002）、连接复核增加 `chat:read`；单聊身份恢复时向被恢复成员推送 `conversation.updated`；前端发送失败 / 15s 未确认标记失败并支持原键重试、网络恢复 / 页面可见立即重连、`too_many_connections` 改为可恢复自动重连；UI 对标 Nextcloud Talk 增强：按天日期分隔条、加载更早视口锚定、群聊头像兜底 / 摘要发送者前缀 / 列表输入中提示、头部通话入口占位（M9）、只读账号输入区禁用；新增 2 个后端回归测试（头像 URL / WS 越权）与 1 个前端单测，后端全量测试与前端 95 个单测、lint、build 通过，双账号经 5173 代理实测 WS 实时收发成功。
- 即时聊天历史记录查询 / 筛选 / 搜索（2026-12-31，对标 Nextcloud Talk）：新增 `GET /chat/messages/search`（关键词匹配消息内容与文件名、日期范围 `from/to`、发送者 `sender_id`、类型 `text/file`、文件名 `filename`、文件 ID `file_id`、会话范围 `conversation_id` 省略为全局有效成员会话，按 id 倒序 `before_id` 游标分页，返回命中摘要 `snippet` 与 `matched_field`；`%`/`_` 按字面量转义；参数校验 400/90001，非成员 403/91003）与 `GET /chat/conversations/:id/messages/:message_id/context?limit=`（目标消息前后各 `limit` 条，默认 25、上限 50）；迁移 `000016_chat_history_index` 增加 `messages(conversation_id, created_at)` 与 `messages(created_at)` 索引。前端新增 `components/chat/ChatSearchPanel.vue`（搜索 / 按日期 / 文件三个页签，支持全部会话搜索、发送者 / 类型 / 日期筛选、快捷区间、按天分组、文件名筛选与加载更多），`ChatView.vue` 头部搜索按钮打开侧栏（宽屏并排、窄屏覆盖），点击结果经上下文接口加载并高亮定位 4 秒；`stores/chat.js` 新增历史上下文模式（`hasNewerByConv`、`jumpToMessage` / `loadNewer` / `backToLatest` / `ensureAtLeast`→`ensureAtLatest`，上下文模式下不误标已读、不混入实时新消息、重连跳过补齐、发送前回到最新）；`utils/chat.js` 新增 `highlightParts` / `buildSearchParams` / `toDateBoundary` / `isDateRangeInvalid` / `applyMessageContext` / `appendSearchResults` / `formatSearchTime` 及单测（前端单测 101 条）；新增 3 个后端回归测试覆盖关键词 / 筛选 / 文件 / 分页 / 日期 / 上下文 / 权限 / 开关。
- 离线下载（2026-12-31，参考 Cloudreve + aria2 / qBittorrent）：迁移 `000019_offline_download` 为 `transfer_tasks` 增加 `source_type / source / torrent_data / external_id / downloader / progress` 并新增 `type=offline`；新增 `internal/offline` 适配包（aria2 JSON-RPC：`getVersion / addUri / addTorrent / tellStatus / forceRemove / removeDownloadResult`；qBittorrent WebUI：登录 cookie、`torrents/add` multipart + tag 回查 hash、`torrents/info / files / delete`；最小 bencode 校验 `.torrent` ≤2MiB）与 `service/offline_service.go` 后台调度（2s 轮询 + wake，单文件 / 多文件种子导入全部文件，冲突策略 rename / overwrite / skip，完成后清理临时文件并调用下载器 Cleanup，全程审计）；新增独立权限 `offline:use`（普通用户默认无，管理员在角色权限矩阵授权）、错误码 `81001~81005`；管理后台新增离线下载开关、下载器选择（aria2 / qBittorrent 任一即可）、RPC / WebUI 地址、加密密钥、可选临时目录与连接测试（`POST /admin/settings/offline/test`）；新增 `GET /offline/availability`、`POST /offline/tasks`（JSON 磁力 / HTTP，multipart 种子），进度与取消 / 重试 / 移除 / 清理统一复用传输列表 `/transfers`（新增 `offline_active` 与离线字段）；前端「全部文件」新增「离线下载」创建对话框，传输列表新增「离线下载」分栏，管理后台新增配置卡片；后端离线模拟下载器集成测试、前端 store 单测 / lint / build 通过，详见 [13-离线下载设计与使用](./13-离线下载设计与使用.md)。
- 文件分享直链分享（2026-12-31，对象存储风格）：`shares.kind` 新增 `direct`（无新迁移，复用 `kind` 列；无密码、不计下载次数上限，仅支持单个文件）；新增独立权限 `share:direct`（普通用户默认无，内置 `admin` / `super_admin` 自动拥有，可在角色权限矩阵授予）与系统设置 `share.direct_enabled`（默认关闭，管理后台「文件直链分享」卡片开启，热生效；关闭后新建与已有直链均立即返回 `50006`）；新增免登录直链接口 `GET|HEAD /api/v1/public/direct/:token`（独立 IP 限流 50 次/秒、突发 100）：图片 / 音视频 / PDF 等安全类型内联返回并支持 `Range` / 移除 `X-Frame-Options`，其余类型（HTML / SVG 等）强制附件 + `CSP: default-src 'none'; sandbox`，`?download=1` 强制附件；每次成功访问记 `direct` 访问日志并累加 `download_count`；`Profile` 下发 `share_direct_enabled`，分享对话框在拥有 `share:direct` 且开关开启时显示「直链分享」选项，创建后自动复制直链，「我分享的」新增类型 tab / 直链徽标 / 复制直链 / 打开，日志新增「直链访问」动作；错误码新增 `50006`；后端集成测试 `share_direct_test.go`、前端单测 / lint / build 通过，详见 [14-直链分享设计与使用](./14-直链分享设计与使用.md)。
- M0 / M1 / M2 / M3 / M4 / M5 / M6 各分项完成清单与本地验证记录见 [09-路线图与参考项目](./09-路线图与参考项目.md)；M7 及之后尚未开始。
- 说明：M0–M6 仅在本地完成验证；GitHub Actions 未在远端触发、Docker 镜像未实际构建（本机无 Docker / make），MySQL / PostgreSQL 迁移分支未做真实数据库集成验证；S3 / OpenList 驱动未接真实服务联调（S3 以配置 / 预签名单测、OpenList 以 httptest 假服务单测验证）；S3 客户端分片直传未实现（上传仍服务端分片后 PutObject）；TOTP 未在真实验证器 App 上扫码联调（单测按 RFC 4226 向量验证）；备份脚本未在真实部署环境演练；前端未做真实浏览器端到端自动化与真机触控验证；内部分享 `edit` 权限尚未开放协同写（当前只读），PDF 导出走浏览器打印而非服务端生成；忘记密码邮件流尚未实现；隐私空间仅访问门禁、文件不加密。

## 核心设计原则

1. **轻**：单二进制 + 一个 SQLite 文件即可运行；不依赖 Redis / MQ / ffmpeg（缩略图使用纯 Go 图像库，可选开关默认关闭）。
2. **原始内容**：上传文件**不加密、不修改内容**（存原始字节）；保留虚拟目录树 + **去重 / 秒传**；不转码、默认不生成缩略图（可按需开启异步图片缩略图，独立对象不修改原文件）→ 低占用；迁移 = DB + 对象库整体搬。
3. **解耦**：元数据在库（标签/备注/分享/隐私/搜索），物理存储驱动可插拔（本地/S3/OpenList）。
4. **少依赖**：前端 DaisyUI（纯 CSS 组件）+ JavaScript；文本/代码/MD 阅读复用 Vditor，PDF/图片/音视频用浏览器原生，避免 pdfjs/highlight.js/viewerjs 等额外依赖。
5. **安全默认**：密码 Argon2id、JWT 轮换、隐私空间独立密码门禁、分享可控可审计。
6. **体验对标 Nextcloud**：左侧应用导航 + 顶栏 + 文件主区 + 右侧详情栏的经典布局。

## 快速开始（开发）

详见 [08-配置部署与开发规范](./08-配置部署与开发规范.md)，简版：

```bash
# 后端（读取 backend/config.yml，首次启动自动建库与迁移；监听 :8080）
cd backend && go run ./cmd/panlite
# 健康检查：http://localhost:8080/healthz

# 前端 dev（Vite 代理 /api、/healthz、/dl → localhost:8080）
cd web && pnpm install && pnpm dev
# 或在 web/ 下同时启动后端与前端：pnpm dev:all
```

单二进制构建（前端构建产物输出到 `backend/web/dist` 并 embed）：`make build`，详见仓库根目录 `README.md` 与 [08-配置部署与开发规范](./08-配置部署与开发规范.md)。