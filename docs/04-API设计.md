# 04 · API 接口设计

## 1. 通用规范
- 基础路径 `/api/v1`；REST，资源名复数；动作类子路径（`/uploads/init`、`/privacy/unlock`）。
- 认证：`Authorization: Bearer <access>`；隐私子树另需 `X-Privacy-Token`；公开分享用 `X-Share-Token`。
- 统一响应：`{ "code": 0, "message": "ok", "data": {}, "request_id": "req_xxx" }`。
- 分页请求 `?page=1&page_size=50&sort=updated_at&order=desc`；响应 `{ items, total, page, page_size }`。
- 幂等：上传 complete、分享创建支持 `Idempotency-Key`（可选）。
- 限流：登录 / 注册 / 找回密码 / 邮箱验证码按 IP 令牌桶 + 全局令牌桶；登录失败三维锁定（IP+账号 5 次 / 账号 10 次 / IP 20 次，指数退避 15min→60min）；`429` + `Retry-After`。
- IP 位置：所有记录 IP 的接口（用户资料 `last_login_ip_location`、会话 `ip_location`、登录日志 / 审计日志 / 分享访问日志 `ip_location`、邀请码 `used_ip_location`）由 ip2region 离线库解析并随记录落库，旧记录为空时按 IP 实时补算；IPv6 暂返回空串。
- 时间 RFC3339；容量字节整数；ID 整数（分享 token / 上传 session 字符串）。
- 文档：swaggo 生成 Swagger，挂 `/swagger/index.html`（生产可关）。

## 2. 错误码

| 区段 | 含义 | 示例 |
|---|---|---|
| 0 | 成功 | |
| 1000x | 认证 | 10001 未登录/token 失效，10002 密码错误，10003 refresh 失效，10004 需 2FA，10005 账号禁用，10006 当前不允许自助注册，10007 邀请码无效，10008 登录失败次数过多锁定 |
| 2000x | 用户/配额 | 20001 用户不存在，20002 用户名占用，20003 配额不足，20004 旧密码错误，20005 邮箱占用，20006 角色不存在，20007 内置角色不可删除，20008 角色仍被用户使用，20009 角色标识已存在 |
| 3000x | 文件 | 30001 不存在，30002 无权限，30003 同名冲突，30004 目标非法（移入自身子树），30005 类型不支持 |
| 4000x | 上传 | 40001 会话过期，40002 分片校验失败，40003 超单文件上限，40004 秒传未命中，40005 合并失败 |
| 5000x | 分享 | 50001 不存在/已取消，50002 已过期，50003 密码错误，50004 超下载次数，50005 无下载权限，50006 直链分享未开启 |
| 6000x | 便签 | 60001 不存在，60002 内容过大 |
| 7000x | 隐私 | 70001 未解锁，70002 密码错误，70003 已锁定（冷却），70004 解锁令牌过期 |
| 8000x | 存储 | 80001 策略不存在，80002 驱动不可用，80003 连通性失败，80004 策略停用，80005 存储空间不足 |
| 8100x | 离线下载 | 81001 离线下载功能未开启，81002 未配置可用的下载器，81003 下载器请求失败，81004 当前下载器不支持该来源类型，81005 来源格式非法 |
| 9100x | 即时聊天 | 91001 聊天功能未开启，91002 会话或消息不存在，91003 非会话成员，91004 连接凭据无效/过期/已使用，91005 消息内容过长，91006 发送过于频繁，91007 目标用户或成员不合法 |
| 9000x | 系统 | 90001 参数校验失败，90002 限流，90003 内部错误 |

HTTP 配合：400 参数 / 401 认证 / 403 权限 / 404 不存在 / 409 冲突 / 429 限流 / 500 内部。

## 3. 端点清单

### 3.1 认证 `/auth`
| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | /auth/register | 公开 | 注册（受注册模式/邀请码约束） |
| POST | /auth/login | 公开 | 登录 → access + refresh |
| POST | /auth/refresh | 公开 | 刷新（轮换 refresh） |
| POST | /auth/logout | 登录 | 吊销当前 refresh |
| POST | /auth/password/forgot | 公开 | 发送重置邮件 |
| POST | /auth/password/reset | 公开 | 凭重置 token 改密 |
| GET | /auth/2fa/setup | 登录 | 生成 TOTP（P2） |
| POST | /auth/2fa/verify | 登录 | 校验并启用（P2） |

> **M1 已实现**：`/auth/register`、`/auth/login`、`/auth/refresh`、`/auth/logout`。登录 / 注册 / 刷新响应含 `access_token`（`token_type=Bearer`，默认 30m）、`refresh_token`、`expires_in`、`refresh_expires_in` 与 `user`（资料 + 角色 + 权限点）；refresh token 同时写入 httpOnly Cookie `panlite_refresh`（`Path=/api/v1/auth`、`SameSite=Strict`、HTTPS 时 `Secure`），`/auth/refresh` 与 `/auth/logout` 支持请求体或 Cookie；连续 5 次登录失败锁定 15 分钟（`10008`），2026-12-30 起升级为三层防撞库（每 IP 令牌桶支持 `login_burst`、全局 `global_qps`、密码哈希并发信号量、`ip+账号 / 账号 / IP` 三维失败计数与指数退避锁定，统一返回 `Retry-After`，见 docs/07 §2.1）。`/auth/password/forgot|reset` 与 2FA 尚未实现。

### 3.2 个人 `/users/me`
| 方法 | 路径 | 说明 |
|---|---|---|
| GET | /users/me | 资料 + 角色 + 权限点 |
| PUT | /users/me | 改昵称/简介/邮箱等 |
| PUT | /users/me/password | 改密（验旧，吊销其它 refresh） |
| POST | /users/me/avatar | 头像上传（客户端裁剪后的图，服务端不做图像处理） |
| PUT | /users/me/preferences | 主题/语言/默认视图/默认策略 |
| GET | /users/me/quota | 各策略配额/用量 |
| GET | /users/me/sessions | 活跃会话 |
| GET | /users/me/login-history | 当前用户登录历史（时间 / IP / 位置 / UA / 结果） |
| DELETE | /users/me/sessions/:id | 下线某会话 |

> **M1 已实现**：`GET /users/me` 返回 `UserDTO + roles + permissions`；`GET /users/me/sessions` 返回 `{ items: SessionDTO[] }`（`current` 标记当前会话）；头像上传使用 multipart 字段 `file`，仅接受 PNG / JPEG / WebP / GIF 且 ≤2MB，服务端不做图像处理，成功返回最新 Profile；公开读取 `GET /api/v1/avatars/:id?v=<version>`。
>
> **登录历史（2026-12-30）**：`GET /users/me/login-history?page=1&page_size=20&success=true|false&time_from=&time_to=` 返回 `{ items: [{ id, ip, ip_location, ua, success, reason, created_at }], total, page, page_size }`，按时间倒序（`id DESC`），默认每页 20 条（上限 200）；`time_from` / `time_to` 支持 RFC3339 / `YYYY-MM-DD HH:mm:ss` / `YYYY-MM-DD`。仅按登录态中的 `user_id` 过滤，忽略客户端传入的 `user_id` 等越权参数；包含成功登录与失败尝试（`wrong_password` / `locked` / `disabled` / `2fa_invalid` 等），两步验证挑战中间步骤 `2fa_required` 不计入；旧记录 `ip_location` 为空时按 IP 实时补算。前端入口：个人设置 → 账号安全 → 登录历史。

### 3.3 文件 `/files`
| 方法 | 路径 | 说明 |
|---|---|---|
| GET | /files | 列表：parent_id/kind/sort/order/keyword/tag_id/starred/分页 |
| GET | /files/tree | 目录树（懒加载） |
| GET | /files/recent | 最近使用 |
| GET | /files/starred | 收藏 |
| GET | /files/search | 全局搜索（名称/备注/标签） |
| GET | /files/:id | 详情（标签/备注/封面/隐私态） |
| POST | /files/folder | 新建文件夹 |
| PATCH | /files/:id | 改 name/remark/cover_file_id/is_starred |
| POST | /files/move | 批量移动 {ids, target_parent_id}（纯元数据） |
| POST | /files/copy | 批量复制（校验配额） |
| DELETE | /files | 批量删除 → 回收站 {ids} |
| GET | /files/:id/download-url | 下载链接（代理/签名/重定向） |
| GET | /files/:id/download | 代理下载（Range） |
| GET | /files/:id/preview-url | 预览链接（图片/音视频/PDF 原生用） |
| GET | /files/:id/content | 文本内容（文本/代码/MD 交 Vditor 渲染） |
| PUT | /files/:id/content | 在线编辑保存文本 / 代码 / Markdown 内容 `{content}` → 更新后的文件 DTO |
| GET | /files/:id/archive | 压缩包目录列表 `?path=`（ZIP / TAR / TAR.GZ / TGZ） |
| GET | /files/:id/archive/content | 压缩包内文本 / 代码 / Markdown 原文 `?path=`（≤2MB） |
| GET | /files/:id/archive/entry | 压缩包内单文件字节流 `?path=&inline=1`（单条提取下载 / 安全类型内联预览） |
| POST | /files/:id/extract | 在线解压 `{target_parent_id, target_name}` → 新建文件夹与解压统计 |
| GET | /files/thumbnails | 批量获取有缩略图文件的签名缩略图地址（`ids=1,2,...`，最多 200） |
| POST | /files/zip | 批量打包 {ids} → 流式/任务 |
| POST | /files/:id/tags | 设置标签 {tag_ids} |

> **缩略图端点（2026-12-30）**：`GET /files/thumbnails?ids=` 仅返回当前用户存在 `thumbnail_key` 的文件（`{items:[{file_id,url,expires_at}]}`，隐私未解锁节点跳过）；签名访问 `GET /api/v1/thumbnail/:id?uid=&exp=&sig=[&ptoken=]`（公开路由，HMAC payload `thumb:userID:fileID:exp`，10 分钟有效，`Content-Type: image/jpeg`、`nosniff`、`Referrer-Policy: no-referrer`、`Cache-Control: private, max-age=600`）。文件 DTO 新增 `has_thumbnail`（bool，图片与视频通用）、`thumbnail_status`（`""/pending/ready/failed`）、`thumbnail_kind`（`image/video/""`，视频为后续封面预留）。系统设置 `GET|PUT /admin/settings` 新增 `thumbnail_enabled`（默认 false）；任务中心类型支持 `thumbnail`。详见 [10-缩略图与视频封面扩展](./10-缩略图与视频封面扩展.md)。

> **压缩包在线预览与解压（2026-12-31，`service/file_archive.go`、`handler/archive.go`）**：
> - `GET /files/:id/archive?path=`：返回 `{ file_id, name, format, path, entries, total, total_entries, total_dirs, total_size, compressed_size, skipped, truncated }`；`entries[] = { name, path, is_dir, size, compressed_size, modified_at, preview_kind }`（当前目录直接子项，目录优先、按名称排序；压缩包未显式记录目录时自动补齐隐式目录；`preview_kind` 复用预览分类，压缩包内嵌套压缩包记为 `none`）；`path` 缺省为根目录，含 `..` / 绝对路径返回 `90001`、不存在返回 `30001`、指向文件返回 `90001`；最多解析 5000 个节点，超出置 `truncated=true`；`skipped` 为被忽略的不安全路径 / 非常规条目数。`preview-url` 对受支持压缩包返回 `kind=archive, supported=true, mode=archive`（不返回内容 URL）；挂载空间 `preview-url` 仍返回 `kind=none`。
> - `GET /files/:id/archive/content?path=`：仅文本 / 代码 / Markdown，≤2MB、合法 UTF-8 且无 NUL，返回 `{ file_id, archive_path, name, kind, extension, language, mime_type, size, content }`，否则 `30005`。
> - `GET /files/:id/archive/entry?path=[&inline=1]`：输出原始字节；`inline=1` 仅允许图片（不含 SVG）/ 音视频 / PDF（`Content-Disposition: inline`、白名单 `Content-Type`），其余返回 `30005`；不带 `inline` 按附件下载（RFC5987 文件名）；统一 `X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`Cache-Control: private`；ZIP 支持本地 `*os.File` 随机读，非可寻址驱动先缓存到 `{upload.temp_dir}/archives`；TAR 按流扫描。隐私子树沿用 `privacyChecker` 门禁与 `X-Privacy-Token`。
> - `POST /files/:id/extract`：body `{ target_parent_id, target_name? }`；在目标目录下新建文件夹（默认名为压缩包去后缀名，同名自动追加 `(1)` 不覆盖），保留压缩包内目录结构并写入同一存储策略（复用同哈希对象 / 秒传，事务内校验并扣减配额，失败清理无引用新对象）；顶层只有一个非空文件夹时自动去除该层（`root_stripped` 返回该名称）；校验单文件上限、压缩包条目数 ≤5000、解压后总大小 ≤2GB，超限返回 `30005`；跳过 Zip Slip（`..` / 绝对路径 / 盘符 / 控制字符）与非普通文件（符号链接等），`skipped` 返回跳过数；图片按系统缩略图开关登记 `pending` 并异步生成；返回 `{ folder, extracted_files, extracted_dirs, skipped, total_bytes, root_stripped? }`；写审计 `file.extract`；需要 `file:write` 权限，隐私子树校验归档节点与目标父目录，挂载空间不提供该接口。
>
> **M2 已实现（2026-12-29）**：
> - `GET /files`：query `parent_id`（缺省 0 = 根）、`kind`（dir/file）、`keyword`（名称/备注模糊）、`sort`（`name` / `size` / `created_at` / `updated_at` / `last_accessed_at`，默认按名称、目录优先）、`order`（`asc` / `desc`）、`page`、`page_size`（默认 50，上限 200）；返回 `{ items, total, page, page_size, total_pages, parent, breadcrumbs }`，`parent` 为当前目录节点（根为 `null`），`breadcrumbs` 为从根到当前目录的路径数组。
> - `GET /files/tree?parent_id=`：懒加载子文件夹，返回 `{ items }`（仅 `dir`）。
> - `GET /files/:id`：返回文件/文件夹详情 + `breadcrumbs`。
> - `POST /files/folder`：`{ parent_id, name }` → 文件夹 DTO。
> - `PATCH /files/:id`：可选字段 `name` / `remark` / `cover_file_id` / `is_starred`（仅改元数据）。
> - `POST /files/move`：`{ ids, target_parent_id }`，批量纯元数据移动；目标为自身或其后代返回 `30004`；同目录重名自动重命名 `name(1).ext`。
> - `POST /files/copy`：`{ ids, target_parent_id }`，批量纯元数据复制（复用同一 `object_key`，引用计数 +1；目录递归复制），重名自动重命名，事务内校验并扣减逻辑配额（超额返回 `20003`）。
> - `DELETE /files`：body `{ ids }`，软删除进回收站（递归整棵子树；仅顶层记 `trashed_parent_id`；`trash.count_in_quota=false` 时同步释放配额）。
> - `GET /files/:id/download`：代理下载；本地驱动直接以 `*os.File` 交给 `http.ServeContent`（支持 Range / 206 / 416）；响应头强制 `Content-Disposition: attachment`（RFC5987 `filename*` + ASCII 回退）、`X-Content-Type-Options: nosniff`、`Content-Security-Policy: sandbox`、`Cache-Control: no-store`；文件夹返回 `30005`。
> - `GET /files/:id/download-url`：返回 `{ url: "/api/v1/files/{id}/download", mode: "proxy" }`（本地签名直链未做，见 06 §3）。
> - `POST /files/zip`：body `{ ids, async? }`；同步模式逐块 `Flush` 流式写出 ZIP（不落大临时文件；目录递归展开、ZIP 内重名去重、目录条目保留）；当 `async=true` 或总大小 > 512MB 或条目数 > 2000 时转 `zip` 后台任务，返回 `{ async: true, task_id }`。
> - `GET /files/zip/:task_id`：下载异步 ZIP 归档（仅本人、24h 有效；任务未完成返回 HTTP 409 + `code 90001`，不存在/非本人/过期返回 404）。
> - 错误码补充：`30001` 不存在、`30003` 同名冲突（回收站恢复冲突由自动重命名处理）、`30004` 目标非法（移入自身/子孙）、`30005` 不支持类型（如下载文件夹）、`40001` 会话过期、`40002` 分片校验失败、`40003` 文件过大（413）、`40004` 秒传未命中、`40005` 合并失败、`20003` 配额不足。
> - 错误码补充（M3）：`30006` 标签不存在、`30007` 同名标签已存在。
> - M4 已实现分享与便签相关全部端点（见 §3.7 / §3.8）；分享创建暂未实现 `Idempotency-Key` 幂等键；M5 已实现隐私空间（§3.9）与存储策略（§3.9.1）全部端点及文件 / 上传 / 回收站 / 搜索 / 分享链路的隐私门禁校验。
>
> **M3 已实现（2026-12-29）**：
> - `GET /files/recent?kind=&page=&page_size=`：按最近访问时间倒序（跨目录，仅 `last_accessed_at` 非空），每条带 `breadcrumbs` 与 `tags`；访问详情 / 下载 / 内容 / 预览 / 打开文件夹会刷新 `last_accessed_at`，新上传（含秒传）文件创建即记为最近访问。
> - `GET /files/starred?kind=&sort=&order=&page=&page_size=`：跨目录列出 `is_starred=true` 的未删除节点，默认按 `updated_at desc`，带 `breadcrumbs` 与 `tags`。
> - `GET /files/search?keyword=&kind=&sort=&order=&page=&page_size=`：全局搜索（匹配名称、备注、标签名，忽略大小写，跨目录，不含回收站）；`keyword` 为空或超 100 字返回 `90001`；结果带 `breadcrumbs` 与 `keyword` 回显。
> - `GET /files?tag_id=`：标签筛选视图（跨目录；支持 `keyword / kind / sort / order / page / page_size`，默认 `updated_at desc`；标签不存在返回 `30006`）；普通列表与所有列表项统一为 `{ ...FileDTO, breadcrumbs? }`，并新增 `tags: []` 标签数组。
> - `PATCH /files/:id`：`cover_file_id` 仅允许设置目录内、可预览图片类型（不含 SVG）的文件，且只能设置在文件夹上，否则 `90001`；传 `0` 清除封面。
> - `GET /files/:id/preview-url`：返回 `{ file_id, name, kind, supported, mode, url, expires_at, mime_type, size }`；`kind ∈ image|video|audio|pdf|text|markdown|none`。图片 / 音视频 / PDF 返回 `mode=signed` + 10 分钟短时效 HMAC 签名链接 `GET /api/v1/preview/:id?uid=&exp=&sig=`（不需 Bearer，签名绑定用户 + 文件 + 过期时间）；文本 / 代码 / Markdown 返回 `mode=api`（`url` 为空，前端调用 `/content`）；SVG、Office 等 `supported=false, kind=none`；文件夹返回 `30005`。
> - `GET /api/v1/preview/:id?uid=&exp=&sig=`（公开签名路由）：仅允许图片（不含 SVG）/ 音频 / 视频 / PDF 内联输出，`Content-Type` 白名单化、`X-Content-Type-Options: nosniff`、`Content-Disposition: inline`（RFC5987）、`Cache-Control: private, max-age=300`、`Referrer-Policy: no-referrer`，支持 Range（`http.ServeContent`）；签名非法 / 过期 / 缺参返回 401 `10001`；HTML / SVG 等即使拿到签名也返回 `30005`，杜绝同源脚本执行。
> - `GET /files/:id/content`：返回 `{ file_id, name, kind, extension, language, mime_type, size, content }`；仅文本 / 代码 / Markdown 且 ≤2MB、合法 UTF-8、无 NUL 字节，否则 `30005`；`language` 供 Vditor 代码高亮。
> - `PUT /files/:id/content`（在线编辑保存）：body `{ content }`，仅文本 / 代码 / Markdown；`content` ≤2MB（超限 `90001`）、合法 UTF-8 且无 NUL 字节（否则 `30005`）；新内容按内容寻址写入同一存储策略并复用同哈希对象，更新文件 `size / sha256 / object_key / updated_at` 并按差值调整配额，旧对象在引用计数归零时清理物理文件；内容未变化时幂等返回当前 DTO；返回更新后的 `FileDTO`。隐私子树未解锁沿用门禁，跨用户返回 `30001`。挂载空间对应 `PUT /storages/:id/content?path=`（body `{ content }`），仅支持 `MountUploader` 挂载驱动，覆盖目标文件并返回 `{ policy_id, path, name, size }`，其余校验规则一致。

### 3.4 回收站 `/trash`
| 方法 | 路径 | 说明 |
|---|---|---|
| GET | /trash | 回收站列表 |
| POST | /trash/restore | 恢复 {ids} |
| DELETE | /trash | 彻底删除 {ids}；空 body = 清空 |

> **M2 已实现**：`GET /trash` 分页返回回收站顶层节点（`items/total/page/page_size/total_pages`）；`POST /trash/restore {ids}` 仅恢复随本次删除的整体子树（原父目录不存在或已删除时恢复到根，重名自动重命名）；`DELETE /trash {ids}` 彻底删除，空 body / 空 `ids` = 清空回收站：删除元数据 → 释放逻辑配额 → 对象引用计数归零后删除物理对象；到期清理由 `purge_trash` 任务按 `trash.retention_days` 执行。

### 3.5 标签 `/tags`
| 方法 | 路径 | 说明 |
|---|---|---|
| GET | /tags | 当前用户标签列表（含 `file_count` 未删除节点计数） |
| POST | /tags | 新建标签 `{name, color?}` |
| PATCH | /tags/:id | 修改 `{name?, color?}` |
| DELETE | /tags/:id | 删除标签及全部文件绑定（不删文件） |
| POST | /files/:id/tags | 覆盖设置文件标签 `{tag_ids}`，返回 `{ items }` |

> **M3 已实现（2026-12-29）**：名称 1–32 字符且同用户下唯一（忽略大小写，冲突 `30007`）；`color` 为空或 `#RRGGBB`（否则 `90001`）。标签接口不单设权限点：读用 `file:read`、写用 `file:write`；标签按 `user_id` 隔离，跨用户访问 / 绑定他人标签返回 `30006`（或文件不存在 `30001`）。`GET /tags/:id/files` 未单独实现，由 `GET /files?tag_id=:id` 承担；删除标签 / 彻底删除文件自动清理 `file_tags`，回收站中的文件保留标签绑定但不计入 `file_count`。

### 3.6 上传 `/uploads`（含秒传）
| 方法 | 路径 | 说明 |
|---|---|---|
| POST | /uploads/instant | 秒传探测 {sha256,size,parent_id,name,policy_id} → 命中返回 file |
| POST | /uploads/init | 初始化分片会话 → session_id/已传分片/预签名（S3） |
| GET | /uploads/:sid | 会话状态 + 已传分片（断点续传） |
| PUT | /uploads/:sid/parts/:index | 上传分片（binary） |
| POST | /uploads/:sid/complete | 合并/确认 → 落原始文件 + 生成 file |
| DELETE | /uploads/:sid | 取消并清理 |

> **M2 已实现**：请求字段 `policy_id`（0 = 默认本地策略）、`parent_id`、`name`（原文件名）、`size`、`sha256`、`conflict`（`rename` 默认 / `overwrite` / `skip`）。
> - `POST /uploads/instant`：命中同策略同 `sha256` + `size` 且物理对象存在 → 复用对象并新建元数据、扣配额，返回 `{ instant: true, file }`；未命中或秒传关闭返回 `40004`；`conflict=skip` 且同目录已有同名文件时返回已存在文件；`overwrite` 时旧文件移入回收站；`rename` 自动 `name(1).ext`。
> - `POST /uploads/init`：返回 `UploadSessionDTO`（`session_id, file_name, file_size, chunk_size, total_chunks, uploaded: [], status, expires_at`）；`size=0` 允许创建空文件会话（complete 直接建 0 字节文件）；分片大小取策略/全局 `upload.chunk_size_mb`（默认 4MB），超 `upload.max_file_size_gb`（默认 10GB）返回 `40003`；同目录重名同样按 `conflict`（仅 `instant` 支持，init 建文件时默认自动重命名）。
> - `GET /uploads/:sid`：会话状态 + 已传分片列表（断点续传）。
> - `PUT /uploads/:sid/parts/:index`：请求体为分片原始字节（`Content-Length` 必须等于分片应有大小，最后一片为剩余字节）；落临时文件并计算 SHA-256 作为 `etag`，重复上传同分片幂等覆盖；返回 `{ part_index, size, etag }`；校验失败 `40002`。
> - `POST /uploads/:sid/complete`：body 可选 `{ conflict }`；校验分片齐全 → 顺序合并边算 SHA-256 并校验大小 → 去重命中复用对象或内容寻址落盘 → 事务内建元数据、扣配额、标记完成；返回文件 DTO；重复 complete 幂等返回首次生成的文件（`upload_sessions.file_id`）；合并失败 `40005` 并清理临时数据。
> - `DELETE /uploads/:sid`：取消并清理临时分片，返回 `{ canceled: true }`。
> - 会话过期（默认 24h）由 `clean_uploads` 后台任务清理。

### 3.7 分享 `/shares` 与公开 `/public/shares`、直链 `/public/direct`
| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| POST | /shares | share:create | 创建分享 |
| GET | /shares | share:read | 我分享的（`kind` / `status` / `page` / `page_size`） |
| GET | /shares/received | share:read | 共享给我 |
| GET | /shares/targets | share:create | 内部分享可选目标（`{users, roles}`，排除自己） |
| PUT | /shares/:id | share:create | 改设置 |
| DELETE | /shares/:id | share:create | 取消（软撤销，幂等） |
| GET | /shares/:id/logs | share:read | 访问日志（分页） |
| GET | /shares/:id/files | share:read | 内部分享：浏览文件夹（目标 ACL） |
| GET | /shares/:id/download/:file_id | share:read | 内部分享：下载（目标 ACL，占用次数） |
| GET | /shares/:id/preview/:file_id | share:read | 内部分享：预览（目标 ACL，不占用次数） |
| GET | /shares/:id/content/:file_id | share:read | 内部分享：文本 / Markdown 内容 |
| POST | /shares/:id/zip | share:read | 内部分享：批量打包（`{ids}`，空则根节点） |
| GET | /public/shares/:token | 公开 | 元信息（是否需密码） |
| POST | /public/shares/:token/unlock | 公开 | 验密 → `{share_token, token_type:"X-Share-Token", expires_in:7200}` |
| GET | /public/shares/:token/files | share_token* | 浏览文件夹（`parent_id` / `page` / `page_size`） |
| GET | /public/shares/:token/download/:file_id | share_token* | 下载（占用下载次数并记日志） |
| GET | /public/shares/:token/preview/:file_id | share_token* | 预览（需 `allow_preview`，不占用次数） |
| GET | /public/shares/:token/content/:file_id | share_token* | 文本 / Markdown 内容（需 `allow_preview`） |
| POST | /public/shares/:token/zip | share_token* | 批量打包（`{ids}`，空则根节点；占用次数并记日志） |
| GET | /public/direct/:token | 公开 | 直链分享：直接返回文件原始内容（安全类型内联，其余强制附件；`?download=1` 强制下载；支持 `Range`） |
| HEAD | /public/direct/:token | 公开 | 直链分享：仅返回响应头（`Content-Length` / `Content-Type` / `Accept-Ranges`） |

> **直链分享实现（2026-12-31，对象存储风格）**：`POST /shares` 新增 `kind:"direct"`（仅单文件，直链另需独立权限 `share:direct` 且管理后台开启 `share.direct_enabled`，否则分别返回 `30002` / `50006`；不支持密码 / 非 0 `max_downloads` / `targets`，传任意一项返回 `90001`；`max_downloads=0`、`allow_preview/allow_download=true`、无密码）。直链地址 `GET|HEAD /api/v1/public/direct/:token` 免登录、挂独立 IP 限流（50 次/秒、突发 100）：图片 / 音视频 / PDF 等安全类型（`IsRawInlineKind`）以原始类型 `inline` 返回，`Cache-Control: private, max-age=300`、`nosniff`、`Referrer-Policy: no-referrer` 并移除全局 `X-Frame-Options` 以支持外部嵌入；其余类型及 `?download=1` 强制 `attachment` + `Content-Security-Policy: default-src 'none'; sandbox` + `Cache-Control: private, no-store`。每次成功响应记 `direct` 访问日志并累加 `download_count`；管理员关闭 `share.direct_enabled` 后新建与已有直链访问均立即返回 `50006`（403），重新开启恢复；取消 / 过期 / 文件删除 / 隐私空间按 `50001` / `50002` 处理。`PUT /shares/:id` 对直链仅允许调整有效期（传非空密码 / 非 0 下载次数 / 目标返回 `90001`）。`Profile` 新增 `share_direct_enabled` 字段供前端控制直链选项显示。详见 [14-直链分享设计与使用](./14-直链分享设计与使用.md)。

> **M4 实现（2026-12-29）**：`*` 表示公开分享未设密码时无需 `X-Share-Token`，设密码时须携带（缺失 / 无效返回 50003 / 403）。`POST /shares` 请求体：`{file_id, kind:"public"|"internal", password?, expire_days?, expires_at?, max_downloads?, allow_preview?, allow_download?, targets?:[{target_type:"user"|"role", target_id, permission:"view"|"edit"}]}`；有效期规则：显式 `expires_at` 优先，否则按 `expire_days`（缺省取配置 `share.default_expire_days`，当前 7；`0` 表示永久；上限 3650 天），`expires_at` 支持 RFC3339 / `YYYY-MM-DD HH:mm:ss` / `YYYY-MM-DD`（按当天 23:59:59）。`PUT /shares/:id` 为部分更新，`password` 传空串表示移除密码（修改 / 移除密码后已签发的 `X-Share-Token` 立即失效）；`expire_days=0` 置为永久。内部分享目标禁止为自己，且至少一个用户或角色。`ShareDTO` 字段：`id, token, kind, status, file_id, file_name, file_kind, file_size, owner_id, owner_name, has_password, expires_at, expired, max_downloads, download_count, view_count, allow_preview, allow_download, targets[{target_type, target_id, name, display_name, permission}], permission?(共享给我时), created_at, updated_at`。`PublicShareMeta`：`token, kind, file_name, file_kind, file_size, owner_name, need_password, allow_preview, allow_download, max_downloads, download_count, view_count, expires_at, created_at`（`GET /public/shares/:token` 访问时 `view_count+1` 并记 `view` 日志）。浏览返回 `ShareBrowseResult{share, parent_id, breadcrumbs[{id,name}], items[FileDTO], total, page, page_size, total_pages}`（单文件分享返回 1 项）。错误映射：`50001` 404（不存在 / 已取消 / 非目标）、`50002` 410（已过期）、`50003` 403（需密码 / 密码错误）、`50004` 403（超出下载次数）、`50005` 403（禁止下载 / 预览）。公开分组挂 IP 限流（默认 20 次 / 秒）。内部 `edit` 权限当前仅存储与展示，尚未开放协同写接口；`view` / `edit` 当前均只读访问。

### 3.8 便签 `/notes`
| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | /notes | note:read | 列表 / 搜索（`keyword` 匹配标题与正文纯文本、`tag_id`、`pinned`、`page`、`page_size`），返回摘要（不含全文，`excerpt` ≤160 rune） |
| POST | /notes | note:write | 新建 `{title?, content?, color?, pinned?, tag_ids?}` |
| GET | /notes/:id | note:read | 详情（含 `content` 全文） |
| PUT | /notes/:id | note:write | 部分更新 `{title?, content?, color?, pinned?, tag_ids?}`（自动保存只传 `content`） |
| DELETE | /notes/:id | note:write | 移入便签回收站（软删除） |
| DELETE | /notes | note:write | 批量移入回收站 `{ids}` |
| POST | /notes/:id/pin | note:write | 置顶 / 取消置顶 `{pinned?}`（可空 body 表示切换） |
| POST | /notes/:id/tags | note:write | 覆盖便签标签 `{tag_ids}` → `{items:[TagDTO]}` |
| GET | /notes/trash | note:read | 便签回收站（分页） |
| POST | /notes/trash/restore | note:write | 恢复 `{ids}` → `{restored}` |
| DELETE | /notes/trash | note:write | 彻底删除 `{ids?}`（`ids` 为空清空回收站）→ `{purged}` |
| POST | /notes/:id/export | note:read | 导出 `{format:"md"|"html"|"pdf"}` → `{format, filename, mime_type, content}`（pdf 返回带打印样式的 HTML，由前端打开新窗口打印） |
| POST | /notes/attachments | note:write | 上传附件（multipart 字段 `file`，≤50 MiB）→ `NoteAttachmentDTO` |
| GET | /notes/attachments/:id?uid=&sig= | 签名 | 稳定 HMAC 签名访问附件（仅「便签附件」系统目录内；图片等安全类型内联，其余强制附件） |
| GET | /notes/file-refs?ids=1,2 | note:read | 附件栏元数据：返回便签已引用网盘文件 / 附件的 `NoteFileRefDTO` 列表（`ids` ≤100；失效 / 非文件 / 隐私空间引用静默跳过） |
| POST | /notes/file-refs | note:write | 为选中的网盘文件生成可插入便签的 Markdown `{file_ids}` → `{items:[NoteFileRefDTO]}`（≤50 个，保持传入顺序去重；图片 `![]()`、其它 `[]()`；文件夹 / 隐私空间文件 90001，不存在 / 非本人 30001） |
| GET | /notes/files/:id?uid=&sig= | 签名 | 稳定 HMAC 签名访问便签引用的网盘文件（独立 `note-file:` 签名域；校验归属与隐私门禁；图片等安全类型内联，其余强制附件） |

> **M4 实现（2026-12-29）**：`NoteDTO` 字段：`id, title, content, excerpt, content_size, pinned, color, tags[{id,name,color,note_count?}], deleted_at?, created_at, updated_at`（列表 / 回收站不含 `content`；详情 / 新建 / 更新返回全文）。约束：标题 ≤255 字符；`content` ≤2 MiB（超限 60002 / HTTP 413）；`color` 为 `#RRGGBB` 或空串；便签不存在 / 非本人 `60001` 404。`NoteAttachmentDTO`：`id, name, size, mime_type, url, markdown, is_image`，其中 `url` 为 `/api/v1/notes/attachments/{id}?uid={userID}&sig={sig}`（稳定签名，无需 Bearer），`markdown` 图片为 `![name](url)`、其它文件为 `[name](url)`。附件存放于用户根目录系统文件夹「便签附件」（`is_system=true`），同名自动重命名，参与配额扣减与对象去重。导出 `md` 自动在标题缺失一级标题时补 `# 标题`；`html` / `pdf` 由内置简易 Markdown→转义 HTML 渲染器生成（含 `@media print` 样式，图片按签名 URL 内联）。权限点：`note:read` / `note:write`（普通用户默认包含）。
>
> **2026-12-30 便签引入网盘文件（参考 Nextcloud）**：`NoteFileRefDTO` 字段：`id, name, size, mime_type, kind（image|video|audio|pdf|text|markdown|none）, url, markdown, is_image`；`url` 为 `/api/v1/notes/files/{id}?uid={userID}&sig={sig}`（稳定签名，HMAC 域 `note-file:{uid}:{fileID}`，与附件 `note-attachment:` 域隔离，无需 Bearer）。`POST /notes/file-refs` 仅允许当前用户拥有的普通文件且不得位于隐私空间子树（即使已解锁，统一 90001「隐私空间中的文件不支持插入便签」）；Markdown 链接文本转义 `\ [ ]` 并折叠换行。被引用文件之后删除会返回 404，被移入隐私空间后受门禁拦截（锁定返回 `70001`），移出后恢复。`GET /notes/file-refs` 用于编辑区「引用文件」栏补充文件名 / 大小 / 类型等元数据，不因个别失效引用报错。

### 3.9 隐私空间 `/privacy`（门禁，不加密）
| 方法 | 路径 | 说明 |
|---|---|---|
| POST | /privacy/folders | 设文件夹为隐私 {file_id, password} |
| PUT | /privacy/folders/:file_id/password | 改隐私密码（需解锁） |
| DELETE | /privacy/folders/:file_id | 解除隐私（需解锁） |
| POST | /privacy/unlock | 解锁 {file_id, password} → unlock_token |
| POST | /privacy/lock | 手动上锁 |
| GET | /privacy/status | 某文件夹解锁状态 |
| POST | /privacy/folders/:file_id/reset | 管理员重置门禁密码（强审计，可选） |

> 隐私子树文件读写仍走 `/files/*`，须携有效 `X-Privacy-Token`，service 校验作用域。**无加密参数**。
>
> **M5 实现（2026-12-29）**：端点与字段如下——
> - `GET /api/v1/privacy/folders` → `{items:[PrivacyFolderDTO]}`（`file_id, name, path, auto_lock_minutes, locked, unlocked, failed_attempts, locked_until, created_at, updated_at`；需 `file:read`）。
> - `POST /api/v1/privacy/folders {file_id, password, auto_lock_minutes?}`：设为隐私空间（仅本人非系统目录、禁止嵌套、自动撤销子树进行中的分享，审计 `privacy.set`；需 `file:write`）。
> - `POST /api/v1/privacy/unlock {file_id, password}`（挂登录限流）：成功返回 `{unlock_token, token_type:"X-Privacy-Token", expires_at, max_expires_at, folder_id, file_id, auto_lock_minutes}`，同时响应头带 `X-Privacy-Token`；失败连续 5 次后冷却（`70002` 密码错 / `70003` 冷却）；审计 `privacy.unlock` / `privacy.unlock_failed`。
> - `POST /api/v1/privacy/lock {file_id}`：`token_version+1` 使该空间全部令牌失效，审计 `privacy.lock`。
> - `PUT /api/v1/privacy/folders/:file_id/password {new_password}`：需已解锁，改密后 `token_version+1` 并返回新解锁结果；审计 `privacy.change_password`。
> - `DELETE /api/v1/privacy/folders/:file_id`：需已解锁，解除保护并清除门禁记录；审计 `privacy.remove`。
> - `GET /api/v1/privacy/status?file_id=`：返回 `{file_id, is_privacy, locked, unlocked, auto_lock_minutes, expires_at, locked_until, failed_attempts}`。
> - `POST /api/v1/privacy/folders/:file_id/reset {new_password}`：管理员重置（需 `user:manage`），重置密码、`token_version+1`、清冷却，强审计 `privacy.admin_reset`。
> - 请求头 `X-Privacy-Token` 在认证中间件校验后写入上下文；令牌有效期剩余不足 80% 时中间件调用 `RenewToken` 并在响应头回写新 `X-Privacy-Token`（滑动 15 分钟、最大会话 2 小时）。令牌格式 `uid:folder:version:iat:exp.HMAC`（HMAC 域 `privacy-unlock:`）。
> - 文件列表 / 树 / 详情 / 内容 / 预览 / 下载 / 修改 / 删除 / 移动 / 复制 / 上传 / 回收站 / 搜索 / 收藏 / 最近 / 标签视图均接入隐私校验：未解锁子树被隐藏（锁定根保留并标记 `is_privacy=true, privacy_locked=true`）或对直接访问返回 `70001` / `70004`；分享创建与更新拒绝隐私子树（`30002`），公开 / 内部访问遇到隐私子树按分享不存在 `50001` 处理；`GET /files/:id/download-url` 在策略 `transfer_mode=direct|redirect` 且驱动支持时返回预签名 / raw_url 直链（`mode` 为对应模式，否则 `proxy`）；隐私文件签名预览 URL 追加 `&ptoken=` 参数。
> - 错误码：`70001` 未解锁、`70002` 隐私密码错误、`70003` 冷却中、`70004` 令牌过期 / 失效。当前实现明确**禁止**隐私子树内文件被分享（即使在解锁状态）。

### 3.9.1 存储策略 `/storages`（M5 多存储）
| 方法 | 路径 | 权限点 | 说明 |
|---|---|---|---|
| GET | /storages | file:read | 仅本人个人存储 + 系统分配空间汇总（不返回管理员全局存储池）→ `{items:[StoragePolicyDTO], system:{quota_bytes,used_bytes,available_bytes,unlimited}}` |
| POST | /storages | file:write | 创建个人存储 `{name, driver:"s3"\|"openlist"\|"webdav", config, transfer_mode?, root_path?}`（local 被拒绝） |
| PUT | /storages/:id | file:write | 更新本人个人存储（仅本人 `owner_id`，跨用户返回 `80001`；密钥留空保留旧值） |
| DELETE | /storages/:id | file:write | 删除本人个人存储（被文件引用或正被设为默认时拒绝） |
| POST | /storages/:id/test | file:write | 测试个人存储连通性 → `{ok:true, message:"连接成功"}`，失败 `80003` |
| POST | /storages/default | file:write | 设置个人默认存储 `{policy_id}`（`0` 或全局池 ID 归一为「系统分配空间」；本人 active 个人策略可定向）→ 返回更新后的 `UserDTO` |
| GET | /admin/storages | storage:manage | 全局存储策略列表 → `{items:[StoragePolicyDTO]}` |
| POST | /admin/storages | storage:manage | 创建全局策略（driver 可为 local / s3 / openlist / webdav；支持 `is_default`） |
| PUT | /admin/storages/:id | storage:manage | 更新全局策略（默认策略不可停用；密钥留空保留原值） |
| DELETE | /admin/storages/:id | storage:manage | 删除全局策略（默认策略 / 有文件引用不可删） |
| POST | /admin/storages/:id/test | storage:manage | 测试全局策略连通性（local 写临时探针文件；s3 查桶存在；openlist 列挂载根目录） |
| POST | /admin/storages/:id/default | storage:manage | 将全局策略设为唯一全局默认（其余全局策略取消默认） |

> **存储池信息与系统级分配（2026-12-30）**：
> - `StoragePolicyDTO` 新增 `priority`（全局存储池分配顺序，数字越小越优先）与容量字段 `total_bytes / free_bytes / used_bytes / capacity_limit_bytes / capacity`；本地存储池（local）通过 statfs / GetDiskFreeSpaceEx 返回真实磁盘剩余可用空间，任意存储池可在 `config.capacity_bytes` 配置容量上限（0 = 不限）。`POST /admin/storages`、`PUT /admin/storages/:id` 支持传入 `priority` 与 `config.capacity_bytes`；`PUT /admin/settings` 支持 `allocation_strategy`（`fill_first` | `most_available`，非法值返回参数错误 `90001`），当前值可由 `GET /admin/settings` 获取。
> - 普通用户 `GET /storages` 不再返回管理员全局存储池，只返回本人个人存储与 `system` 系统分配空间汇总；`GET /users/me/quota` 同样只包含一项「系统分配空间」（`policy_id=0, is_system=true`，汇总全局池配额）与本人启用的个人存储。上传时用户传入全局池 ID 不会定向到具体池，统一走系统分配。
> - 系统级存储分配由 `PUT /admin/settings` 的 `allocation_strategy` 控制：`fill_first`（默认，顺序填充：按 `priority ASC, id ASC` 选择第一个剩余空间足够的启用全局池，满后切换到下一个）、`most_available`（剩余空间优先）。所有池均满时上传返回 HTTP 507 + `code 80005`（存储空间不足）。全局池配额统一记在 `user_quotas.policy_id=0`（系统配额），用户迁移前指在全局池上的 `default_policy_id` 自动回退为 0。
>
> **M5 实现（2026-12-29）**：`StoragePolicyDTO` 字段：`id, owner_id, personal, name, driver, config（脱敏）, root_path, transfer_mode, max_file_size, chunk_size, status, is_default, has_secret, file_count, created_at, updated_at`。全局默认策略不能停用或删除，删除前校验文件引用（默认策略或存在文件引用时返回 HTTP 409 冲突）；`storage_policies` 的个人策略 `is_default` 始终为 false，用户默认记录在 `users.default_policy_id`。审计动作：管理员 `storage.create / storage.update / storage.delete`，用户 `storage.personal.create / storage.personal.update / storage.personal.delete / storage.user.set_default`。错误码：`80001` 策略不存在（含跨用户）、`80002` 驱动不可用、`80003` 连通失败、`80004` 策略停用（停用策略作为默认 / 写入等业务校验）、`80005` 存储空间不足（所有存储池均已满）。路由 `/api/v1/storages*` 注册在需登录分组下（`file:read` / `file:write`），`/api/v1/admin/storages*` 需 `storage:manage`。

> **WebDAV 挂载与挂载空间互传（2026-12-31）**：
> - `driver="webdav"` 支持个人存储与管理员全局存储池（`/api/v1/admin/storages` 同样可创建 / 更新 / 测试 / 删除）；`config` 字段：`base_url`（http/https，如 `https://host/webdav`）、`username`、`password`、`mount_path`（可选子路径，空 = base_url 根）、`user_agent`（可选，客户端标识 / User-Agent，最长 255 字符、禁止换行与控制字符，首尾空白自动去除；留空或清空即使用默认值 `Go-http-client/1.1;PanLite/{版本号}`（版本号为后端 `version.Version`，未注入时为 `dev`），非敏感字段正常返回）；`username` 与 `password` 必填，`transfer_mode` 固定 `proxy`；`password` 属敏感字段（`has_secret=true`，返回脱敏，更新留空保留原值）。个人存储 `browsable=true`，与 S3 / OpenList 共用既有挂载空间接口：`GET /storages/:id/files?path=`、`GET /storages/:id/preview?path=`、`GET /storages/:id/content?path=`、`GET /storages/:id/raw-preview?path=`、`GET /storages/:id/download?path=`、`POST /storages/:id/files?path=`（multipart 上传，保持原文件名与当前路径，不覆盖同名文件）、`DELETE /storages/:id/files?path=`。
> - **保存到我的文件（导入，后台异步）**：`POST /storages/:id/import`（`file:write`），body `{path:"远程文件或文件夹相对路径（必填，空则 400/90001）", parent_id?: 0, conflict?: "rename"|"overwrite"|"skip"（默认 rename）}`；**2026-12-31 起改为后台传输任务**：入队时同步校验远端路径存在（`StatMount`）、目标文件夹归属与隐私门禁，通过后立即返回传输任务记录（`TransferDTO`，`status=pending`，见 §3.14），大文件无需停留在页面等待；服务端传输 worker 后台执行：先 `StatMount` 判断类型，**单文件**从挂载空间流式拉取到 `{upload.temp_dir}/imports/` 临时文件并同步计算 SHA-256，校验策略单文件上限与配额后按内容寻址写入目标存储（同策略同哈希同大小复用已有对象去重），事务内处理同名冲突、扣配额、建元数据并投递缩略图任务；**文件夹**递归下载整个目录树并保留目录结构（含空文件夹）保存到目标文件夹下：顶层先按冲突策略确定根文件夹（`skip` / `overwrite` 复用同名文件夹合并导入，`rename` 新建 `名称 (n)` 文件夹），内部递归时目录优先于文件；同名目录在 `skip`/`overwrite` 下复用合并、`rename` 下新建别名目录；同名文件按 `conflict` 处理（`rename` 自动重命名并导入、`overwrite` 旧文件进回收站后写入新文件、`skip` 跳过不下载）；单个文件失败（超单文件上限、远端读取失败、重名冲突等）不中断整个文件夹，记录到 `errors`（最多 20 条摘要）并计入 `failed_count`；保护阈值：最多遍历 5000 个条目、递归深度不超过 32 层，超出后停止继续遍历并在 `errors` 中说明。传输完成后任务 `result` 为 `MountTransferResult`：单文件 `{policy_id, direction:"import", remote_path, name, size, file: FileDTO}`；文件夹额外包含 `is_dir: true, imported_count, skipped_count, failed_count, errors`（`name` 为实际落盘的根文件夹名称，`size` 为导入文件总大小，`file` 为根文件夹 DTO），`conflict=skip` 单文件命中时 `file` 为已存在文件 DTO（不重复占用配额）。进度（`transferred_bytes / current_file / imported_count` 等）通过 `GET /transfers` 轮询查看。
> - **上传到挂载空间（导出，后台异步）**：`POST /storages/:id/export`（`file:write`），body `{file_id, path?: 目标目录相对路径（空串=挂载根目录）}`；入队时同步校验目标目录存在且为文件夹、文件归属、策略单文件上限与同名冲突（目标已存在同名文件 / 文件夹返回 HTTP 409 + `30003`，不自动重命名、不覆盖；目录不存在返回 404；文件夹不支持导出），通过后立即返回传输任务记录（`status=pending`）；后台 worker 执行时复用下载校验（含隐私门禁）并流式 `Get → PutMount`，严格保持原文件名；完成后任务 `result` 为 `{policy_id, direction:"export", remote_path, name, size}`。
> - **适用范围**：导入 / 导出基于 `MountBrowser` / `MountUploader` 接口，对 **WebDAV、S3、OpenList** 三类挂载空间统一生效。审计动作：`file.import_mount`（含 policy_id / remote_path / sha256 / dedup）与 `storage.export_mount_file`（含 file_id / path / size）。跨用户访问他人存储策略统一返回 `80001`（HTTP 404）。临时文件由 `clean_uploads` 周期任务清理超过 24 小时的残留。
> - **全局 WebDAV 存储池（2026-12-31）**：管理员创建 `driver="webdav"` 的全局策略（`owner_id=0`）时，该 WebDAV 挂载目录作为系统级存储池使用：上传按内容寻址写入对象（`{mount_path}/{policy_id}/objects/...`），由系统级分配策略（`priority` / `fill_first` / `most_available` / `capacity_bytes`）分配给用户；`browsable=false`（不进入用户挂载空间列表，普通用户不可见其配置 / 凭据，仅 `GET /admin/storages` 返回给 `storage:manage`）。连通性测试、用量 / 容量统计、默认池设置、删除保护与 local / s3 / openlist 一致。

### 3.10 管理 `/admin`（需权限点）
| 方法 | 路径 | 权限点 |
|---|---|---|
| GET | /admin/dashboard | dashboard:view |
| GET/POST | /admin/users | user:manage |
| GET/PUT/DELETE | /admin/users/:id | user:manage |
| PUT | /admin/users/:id/quota | quota:manage |
| PUT | /admin/users/:id/roles | user:manage |
| PUT | /admin/users/:id/status | user:manage |
| POST | /admin/users/:id/reset-password | user:manage |
| GET/POST | /admin/roles | role:manage |
| PUT/DELETE | /admin/roles/:id | role:manage |
| PUT | /admin/roles/:id/permissions | role:manage |
| GET | /admin/permissions | role:manage |
| GET/POST | /admin/storages | storage:manage |
| PUT/DELETE | /admin/storages/:id | storage:manage |
| POST | /admin/storages/:id/test | storage:manage | 同 §3.9.1 |
| POST | /admin/storages/:id/default | storage:manage | 设为全局默认 |
| GET/PUT | /admin/settings | setting:manage |
| GET/POST | /admin/invite-codes | setting:manage | 邀请码列表（`status=unused\|used` / `page` / `page_size`）；POST `{count, note}` 按 UUID 生成（单次 1-20 个） |
| DELETE | /admin/invite-codes/:id | setting:manage | 仅可删除未使用邀请码，已使用记录保留 |
| GET | /admin/audit-logs | audit:view |
| GET | /admin/audit-logs/export | audit:view | 导出 CSV（带 BOM，上限 10000 行） |
| GET | /admin/login-logs | audit:view |
| GET | /admin/tasks | task:view | `type` / `status` 筛选 |

> **M1 已实现**：`/admin/users` 全部端点（列表支持 `page/page_size/keyword/status`）、`/admin/roles` 全部端点与 `GET /admin/permissions`（返回 14 项权限目录 `{ resource, action, name, group }`）。创建用户密码留空时返回 `initial_password`（仅本次可见）且 `must_change_password=true`；禁用用户或重置密码会吊销其全部会话；越权返回 HTTP 403 + `code 30002`。`/admin/storages` 已在 M5 实现（见 §3.9.1）。

> **M6 已实现（2026-12-29）**：`GET /admin/dashboard`（用户 / 文件 / 回收站 / 分享 / 任务统计 + 存储策略用量分布 + 最近登录 5 条 + 最近审计 10 条）、`GET|PUT /admin/settings`（可写键：`site.name` / `site.logo` / `site.vditor_cdn` / `auth.register_mode` / `auth.password_min_length` / `quota.default_bytes` / `trash.retention_days` / `share.default_expire_days` / `share.max_downloads` / `share.direct_enabled`（直链分享总开关，默认关闭，2026-12-31 新增）；数据库优先、`config.yml` 回退热生效）、`GET /admin/audit-logs`（`action` / `user_id` / 时间范围 / 分页）、`GET /admin/audit-logs/export`（CSV 带 BOM，响应为 `text/csv` 而非 JSON 信封）、`GET /admin/login-logs`、`GET /admin/tasks`（query `type` / `status`）。

> **邀请码管理（2026-12-30）**：`GET /admin/invite-codes?status=unused|used&page=&page_size=` 返回 `{items:[{id,code,status,created_by,created_by_username,used_by,used_by_username,used_at,used_ip,used_ip_location,note,created_at,updated_at}],total,page,page_size}`；审计日志导出 CSV 在 `IP` 后增加 `IP位置` 列。`POST /admin/invite-codes {count, note}` 按 UUID 生成（count 默认 1、上限 20）；`DELETE /admin/invite-codes/:id` 仅删除未使用邀请码（已使用返回 400/90001）。注册时邀请码校验失败或已被使用返回 `10007`；使用人与使用时间写入 `invite_codes` 表。

> **M6 用户端新增（2FA）**：`POST /users/me/2fa/setup`（生成 TOTP 密钥与 `otpauth://` 链接，返回 `secret` / `otpauth_url`，需 `POST /users/me/2fa/enable` 携 6 位验证码确认后才生效）、`POST /users/me/2fa/enable {code}`、`POST /users/me/2fa/disable {password}`（需密码确认）；`totp_enabled` 随用户资料下发。登录 `POST /auth/login` 请求体新增可选 `totp_code`：开启 2FA 未带码或校验失败返回 401 + `10004`（`ErrNeed2FA` / `ErrTOTPInvalid`），前端据此展开动态验证码输入。

> **M7 邮箱体系（2026-12-30）**：
> - **管理后台邮箱配置**：`GET|PUT /admin/settings` 新增键 `mail.enabled` / `mail.host` / `mail.port` / `mail.user` / `mail.password` / `mail.from` / `mail.ssl`（数据库设置优先、`config.yml` 回退，热生效）；响应只回传 `mail_password_set`（不返回密码明文，密码使用主密钥加密存储），更新时 `mail_password` 省略或留空表示保持已保存密码不变。`POST /admin/settings/mail/test {to}` 使用已保存配置发送测试邮件。
> - **Vditor 资源加载模式（2026-12-31）**：`GET|PUT /admin/settings` 新增 `vditor_cdn`（默认 `/vditor` 本地自托管；可设为 `https://unpkg.com/vditor@<版本号>` 等线上 CDN，或 `http://` 内网镜像；也可写 `/` 开头的站内路径）。校验规则：仅接受单个 `/` 开头的站内路径或 `http(s)://host...` 地址，去掉末尾 `/`，拒绝 `javascript:`、协议相对 `//`、带 userinfo / query / fragment 或空白引号尖括号的值（非法返回参数错误 `90001`）。保存后热生效：`/api/v1/system/info` 的 `vditor_cdn` 立即变化，SPA 页面的 CSP 自动把 CDN 源追加到 `script-src` / `style-src` / `img-src` / `media-src` / `font-src` / `connect-src`；切回 `/vditor` 即恢复仅同源策略。`https://unpkg.com/vditor@*` 视为「unpkg 公共 CDN」预设：前端归一化为当前内置 Vditor 版本（构建期从 `node_modules/vditor/package.json` 注入，v4.0.1 对应 `https://unpkg.com/vditor@4.0.1`），升级 vditor 后旧库值无需手工修改即自动跟随。
> - **忘记密码（邮箱验证码）**：`POST /auth/password/forgot {identifier}` 向账号绑定邮箱发送 6 位验证码（10 分钟有效、60 秒内不可重发、最多尝试 5 次；账号不存在/未绑定邮箱静默返回成功防枚举）；`POST /auth/password/reset {identifier, code, new_password}` 校验验证码后重置密码并吊销该用户全部 refresh token。管理员关闭邮箱服务时两个接口返回 400/`10010`。
> - **邮箱二次验证**：用户资料新增 `email_2fa_enabled`（迁移 `000011_email_2fa`）；`POST /users/me/2fa/email/send` 发送开启确认码、`POST /users/me/2fa/email/enable {code}` 开启、`POST /users/me/2fa/email/disable {password}` 关闭。开启后登录 `POST /auth/login` 除 `totp_code` 外也接受 `email_code`（与 TOTP 任一通过即可）；`POST /auth/2fa/email/send {username, password}` 校验账号密码后向绑定邮箱发送登录验证码，返回 `{sent, masked_email}`。更换或清空绑定邮箱会自动关闭邮箱二次验证；管理员关闭邮箱服务时登录不再要求邮箱验证码，避免用户被锁死。
> - **新增错误码**：`10009` 邮箱验证码错误或已过期、`10010` 邮箱服务未开启、`10011` 账号未绑定邮箱、`10012` 邮件发送失败、`10013` 验证码发送过于频繁。

### 3.11 系统
GET /healthz（DB ping）；GET /api/v1/system/info（站点名/Logo/版本/注册模式/密码最小长度/邮箱服务是否开启，公开）。

> `/api/v1/system/info` 返回 `{ site_name, site_logo, vditor_cdn, version, register_mode, invite_required, password_min_length, mail_enabled }`；登录 / 注册页据此展示站点名并判断注册入口与邀请码字段，`mail_enabled=true` 时开放「忘记密码」与邮箱验证码登录入口；`vditor_cdn` 为当前生效的 Vditor 运行时资源地址（默认 `/vditor` 本地自托管，或 `https://unpkg.com/vditor@<版本号>` 等 CDN，见 `GET|PUT /admin/settings` 的 `vditor_cdn`）。

### 3.12 WebDAV `/webdav`

基于 `golang.org/x/net/webdav` 暴露标准 WebDAV 协议（非 JSON 信封，直接返回 WebDAV / HTTP 响应），个人文件空间根目录即挂载点 `http://<host>/webdav`，兼容 Windows 资源管理器、macOS 访达、RaiDrive、rclone 等客户端。

- **认证**：`Authorization: Basic`（用户名或邮箱 + **设备专用密码** `plwd_<凭据ID>_<secret>`，兼容所有客户端）或 `Authorization: Bearer <access_token>`；认证失败统一返回 401 + `WWW-Authenticate: Basic realm="PanLite WebDAV", charset="UTF-8"`。设备专用密码与账号登录密码解耦（不保存明文，仅存 secret 的 Argon2 哈希，创建时一次性展示），需先在个人设置开启 WebDAV 开关，未开启 / 凭据已吊销时 Basic 与 Bearer 均返回 401。Basic 使用独立失败计数命名空间（key 前缀 `webdav|`），不影响网页登录；成功凭据短时缓存 5 分钟，每次命中仍实时校验账号状态、WebDAV 开关与凭据吊销 / 哈希，禁用 / 关闭开关 / 吊销立即失效。每次认证成功后按 1 分钟节流更新设备最近使用时间、IP / 位置与 UA。
- **权限**：`OPTIONS / GET / HEAD / POST / PROPFIND` 需要 `file:read`，其余写方法（`PUT / DELETE / MKCOL / COPY / MOVE / LOCK / UNLOCK / PROPPATCH`）需要 `file:write`，与网页端 RBAC 一致，越权返回 403。
- **设备管理接口**（JSON 信封，个人中心 `/api/v1/users/me/webdav*`）：
  - `GET /users/me/webdav` → `{ enabled, username, path: "/webdav", devices: [{ id, name, last_used_at, last_ip, last_ip_location, last_user_agent, created_at }] }`（`file:read`；只列未吊销设备，不回显密码或哈希）。
  - `PUT /users/me/webdav` body `{ enabled: boolean }` → 同 GET 结构（`file:write`；审计 `webdav.toggle`；关闭后所有设备立即失效，凭据保留，重新开启恢复）。
  - `POST /users/me/webdav/devices` body `{ name }`（1–64 字符、需先开启 WebDAV、单用户最多 20 个未吊销设备）→ `{ device, username, password }`（`file:write`；`password` 为设备专用密码，**仅本次返回**；审计 `webdav.device_create`）。
  - `PATCH /users/me/webdav/devices/:id` body `{ name }` → 设备对象（`file:write`；审计 `webdav.device_rename`）。
  - `DELETE /users/me/webdav/devices/:id` → `{ revoked: true }`（`file:write`；立即吊销且不可恢复，重复吊销 / 不存在返回 404 / 业务码 20010；审计 `webdav.device_revoke`）。
- **支持方法**：`OPTIONS`、`GET`、`HEAD`、`POST`、`PUT`、`DELETE`、`MKCOL`、`COPY`、`MOVE`、`LOCK`、`UNLOCK`、`PROPFIND`、`PROPPATCH`（属性修改未实现，返回 403）。
- **路径与元数据**：URL 路径逐段映射 `files` 表目录树（不拼接本机路径，非法路径段按不存在处理）；文件内容仍走内容寻址对象库。
- **PUT 写入**：请求体先写本地临时文件，结束时计算 SHA-256，按存储策略落对象（同策略同内容命中复用），并校验单文件大小上限与配额。新建同名文件返回冲突；覆盖已有文件为**原地更新**（保留文件 ID、标签、收藏、分享等关联），按 `新大小 - 旧大小` 扣减 / 释放配额，旧对象无引用时清理（含旧缩略图），内容变化时重置并按需重新生成缩略图。
- **GET / HEAD**：支持 `Range` 分段下载与 `ETag`（内容 SHA-256）条件请求；不可 Seek 的存储驱动（如 OpenList）会先落到本地临时文件再响应。
- **DELETE**：进入回收站（与网页端一致），由回收站彻底删除 / 定时任务清理物理对象。
- **MOVE / COPY**：`Destination` 头使用同主机 `/webdav` 前缀路径；`Overwrite: T` 覆盖目标（先删除目标再移动 / 复制），`F` 且目标存在返回 412；`COPY` 目录按 `Depth` 递归。
- **LOCK / UNLOCK**：进程内按用户隔离的写锁（`webdav.NewMemLS` 语义），服务重启后锁失效；持锁修改需携带 `If` 条件头。
- **隐私空间**：WebDAV 无隐私解锁令牌，隐私空间根及其内部节点整体不可见（列表隐藏、访问返回 404、禁止写入 / 删除 / 移动）；包含隐私子空间的普通目录不允许整目录移动 / 删除（返回 403）。
- **两步验证账号**：Basic 使用设备专用密码而非账号登录密码，开启 TOTP / 邮箱二次验证的账号同样可以创建并使用 WebDAV 设备凭据，无需也不能在 Basic 中携带动态验证码。
- **审计**：PUT 记 `file.webdav_put`（含 `overwrite` / `dedup`），建目录 / 删除 / 移动 / 重命名沿用 `file.create_folder` / `file.delete` / `file.move` / `file.update` 审计。
- **已知限制**：配额不足 / 单文件超限时 PUT 的 `Close` 返回错误，受 `x/net/webdav` 实现所限客户端收到 405（而非 507），不会留下文件元数据；临时文件目录 `upload.temp_dir/webdav` 超过 24 小时的残留由 `clean_uploads` 周期任务清理。

### 3.13 即时聊天 `/chat`（M8，2026-12-30；2026-12-31 新增历史搜索 / 筛选 / 消息上下文）

所有 REST 接口需登录并校验权限点；服务层再校验 `chat.enabled` 总开关（关闭返回 403 / `91001`）与会话成员身份（非成员返回 403 / `91003`）。响应用统一 JSON 信封。

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/chat/users?keyword=` | `chat:read` | 可发起聊天的活跃用户列表 `{items:[{id,username,nickname,display_name,avatar}]}`（排除本人；`avatar` 为 `/api/v1/avatars/:id?v=` 可访问 URL，非原始文件键） |
| GET | `/chat/conversations` | `chat:read` | 当前用户会话列表（按 `last_message_at` 倒序；含成员、最后一条消息、`unread_count`、`my_role`） |
| POST | `/chat/conversations` | `chat:create` | body `{type:'dm'|'group', name?, member_ids:[...]}`；单聊按 `pair_key` 幂等复用并恢复退群成员；群聊名称 1–64 字符、1–200 人 |
| GET | `/chat/conversations/:id` | `chat:read` | 会话详情（成员、未读数） |
| PUT | `/chat/conversations/:id` | `chat:write` | 群主 / 管理员改名、`add_member_ids`、`remove_member_ids`（不可移除群主）；广播 `conversation.updated` |
| DELETE | `/chat/conversations/:id` | `chat:write` | 群聊：群主解散（写审计 `chat.dissolve`，广播 `removed+dissolved`）；成员退出（`removed`）。单聊：退出并可被重新拉起恢复 |
| GET | `/chat/conversations/:id/messages?before_id=&after_id=&limit=` | `chat:read` | `after_id>0` 为断线增量补齐（升序）；否则按 `before_id` 向前分页（`limit` 默认 50、上限 100，`has_more` 表示还有更早） |
| GET | `/chat/conversations/:id/messages/:message_id/context?limit=` | `chat:read` | 消息上下文（对标 Nextcloud Talk `GET /chat/{token}/{messageId}/context`）：返回目标消息及前后各最多 `limit` 条（默认 25、上限 50），按 id 升序 `{target_id, items, has_more_before, has_more_after}`；目标消息须属于该会话且未撤回 / 删除，否则 404 / `91002`（非成员 403 / `91003`） |
| GET | `/chat/messages/search?keyword=&conversation_id=&from=&to=&sender_id=&type=&filename=&file_id=&before_id=&limit=` | `chat:read` | 聊天记录搜索 / 筛选（对标 Nextcloud Talk 消息搜索的 term / since / until / person / conversation 过滤）：按消息 id 倒序返回 `{items:[{message, conversation_id, conversation_name, conversation_type, snippet, matched_field}], has_more}`；`before_id` 游标翻页，`limit` 默认 30、上限 100 |
| POST | `/chat/conversations/:id/messages` | `chat:write` | body `{type:'text'|'file', content?, file_id?, reply_to_id?, client_msg_id?}`；文本 ≤4000 字符（`91005`）；`client_msg_id` 幂等；每用户限流（`91006`）；成功广播 `message.new` 并返回消息 DTO |
| POST | `/chat/conversations/:id/read` | `chat:write` | body `{message_id}`；已读位置只前进不回退，广播 `read` 并返回 `{last_read_message_id, unread_count}` |
| POST | `/chat/ws-ticket` | `chat:read` | 签发一次性 WS ticket `{ticket, expires_in:30, expires_at}`（内存保存，30 秒有效，消费即失效，重复使用返回 401 / `91004`） |
| GET | `/chat/ws?ticket=` | ticket | WebSocket 握手（不走 JWT 中间件，避免 token 进日志 / URL）。见 §5 |
| GET | `/chat/files/:id?uid=&sig=` | 签名 + 成员校验 | 聊天文件消息内容访问（`<img>` / `<a>` 无法带 Bearer）；`sig=HMAC("chat-file:uid:fileID")`，服务层校验签名与会话成员身份，且目标文件仍须满足非隐私 / 非回收站等条件 |

- **聊天记录搜索与筛选（2026-12-31，对标 Nextcloud Talk）**：
  - **范围**：指定 `conversation_id` 时校验调用者为该会话有效成员（非成员 403 / `91003`、会话不存在 404 / `91002`）；省略 `conversation_id` 为全局搜索，仅检索调用者当前仍为有效成员（`conversation_members.left_at IS NULL`）的全部会话，并返回 `conversation_name`（单聊为对方展示名、群聊为群名）与 `conversation_type`。
  - **条件**：`keyword` 不区分大小写模糊匹配消息内容**或文件名**（≤100 字符；`%`、`_` 作为字面量转义，转义符 `!`，三方言通用）；`filename` 仅匹配文件消息的文件名（≤120 字符，与 `type=text` 互斥）；`type` 仅支持 `text` / `file`（`all` 或留空为全部）；`sender_id` 按发送者筛选；`file_id` 按引用的文件精确筛选；`from` / `to` 为闭区间时间范围，支持 RFC3339、`YYYY-MM-DD HH:mm:ss`、`YYYY-MM-DD`（无时区按服务器本地时区解释，仅日期时 `to` 取当天 23:59:59）；全部条件省略时等价于按 id 倒序分页浏览历史记录。参数不合法统一 400 / `90001`。
  - **结果**：排除已撤回 / 删除消息；`snippet` 为命中摘要（命中内容时围绕命中位置前后截断并加省略号，命中文件名时为文件名本身，无关键词时为折叠空白后的内容 / 文件名），`matched_field` 标识 `content` 或 `filename`；`message` 为完整消息 DTO（文件消息带签名访问 URL）。
  - **客户端交互（Nextcloud Talk 式）**：搜索结果 / 筛选结果点击后调用上下文接口定位到目标消息并高亮；进入历史上下文模式后 `has_more_after=true` 时前端显示「加载更新消息 / 回到最新消息」，期间不自动标记新消息已读，也不把实时新消息拼入历史窗口（避免断档）；离开 / 发送消息前自动回到最新视图。
- **文件消息 ACL**：发送时校验文件属于发送者、非文件夹、不在回收站、不在隐私子树；下载时 `PrepareChatFile` 通过 `FindFileMessageOwner` 定位引用该文件的会话并校验当前用户成员身份，再以发送者身份走现有文件下载（隐私 / 删除自动拒绝）。
- **WS 信封**：`{v:1, type, ts, data}`。客户端 → 服务端：`message.send`（同 REST 发送字段）、`read`、`typing`、`ping`；服务端 → 客户端：`message.ack`（含 `client_msg_id`）、`message.new`、`conversation.updated`（`removed` / `dissolved` / `conversation`）、`typing`、`read`、`pong`、`error`、`auth.expired`（`reason: too_many_connections | session_invalid | server_shutdown`）。
- **WS 权限等价（2026-12-30 加固）**：WS 上行 `message.send` 与 REST 一样强制 `chat:write`（只读用户返回 `error` / `30002` 并携带 `client_msg_id`，消息不落库）；连接握手与 5 分钟周期复核同时校验 `chat:read`。`error` 事件携带 `client_msg_id` 时前端将乐观消息标记为失败并支持原键重试（服务端幂等，不会重复落库）。
- **头像字段口径（2026-12-30 修复）**：会话 `avatar`、成员 `avatar`、消息 `sender_avatar` 统一经 `avatarURL(u)` 输出 `/api/v1/avatars/:id?v=<版本>`，与个人资料 DTO 一致；此前误输出 `users.avatar` 原始文件键导致前端头像 404。
- **单聊身份恢复广播（2026-12-30 修复）**：曾退出单聊的成员被新消息自动恢复身份时，服务端向其推送 `conversation.updated`，会话列表实时出现该会话（此前仅刷新页面可见）。
- **管理后台开关**：`GET /admin/settings` 返回 `chat_enabled`，`PUT /admin/settings` 可携带 `chat_enabled`；仅 `super_admin` 可修改，其他管理员即使拥有 `setting:manage` 也返回 403 / `30002`；`GET /users/me`（Profile）返回 `chat_enabled` 供前端决定入口显示。

### 3.14 传输列表 `/transfers`（2026-12-31，挂载互传后台化）

挂载空间「保存到我的文件」（import）与「上传到挂载空间」（export）改为**后台异步传输**：点击保存后接口立即返回任务记录，服务端传输 worker（进程内 2 并发）后台执行并持续记录进度，前端右上角「传输列表」轮询查看，大文件无需停留在页面等待（对标百度网盘传输列表）。任务表 `transfer_tasks` 见 [03 §3.18](./03-数据库设计.md)。

| 方法 | 路径 | 权限点 | 说明 |
|---|---|---|---|
| POST | /storages/:id/import | file:write | 入队导入任务（远端 → 全部文件），立即返回 `TransferDTO`（`status=pending`）；路径 / 目标目录校验错误同步返回（见 §3.9.1） |
| POST | /storages/:id/export | file:write | 入队导出任务（全部文件 → 远端），立即返回 `TransferDTO`；同名冲突 / 目录不存在等校验错误同步返回 |
| GET | /transfers?type=&limit= | file:read | 当前用户传输任务列表（id 倒序，`limit` 默认 100、上限 200；`type` 可选 `import`/`export`/`offline`）→ `{items:[TransferDTO], import_active, export_active, offline_active}`（各类型 pending+running 数量，供顶栏角标 / 分栏角标） |
| GET | /transfers/:id | file:read | 单个任务（含实时进度与完成 `result`）；仅本人可见，跨用户 404 |
| POST | /transfers/:id/cancel | file:write | 取消：排队中直接置 `canceled`；运行中通知 worker 中断（下一个数据块生效）；离线任务委托 OfflineService（调用下载器移除下载并清理）；已结束返回 400 |
| POST | /transfers/:id/retry | file:write | 重试失败 / 已取消任务：清空进度重新入队，返回重置后的 `TransferDTO`；离线任务重新校验 `offline:use` 权限、开关与下载器配置；其他状态返回 400 |
| DELETE | /transfers/:id | file:write | 移除已结束（done/failed/canceled）记录；运行中 / 排队中返回 400（需先取消） |
| DELETE | /transfers?type= | file:write | 清理当前用户全部已结束记录（可按类型，含 `offline`）→ `{deleted:n}` |

**TransferDTO 字段**：`id, type(import|export|offline), policy_id, policy_name（入队快照）, name, remote_path（import=远端源路径；export=目标目录）, parent_id, file_id（export 源文件）, is_dir, conflict, size（单文件总字节，0=未知；文件夹导入为 0）, transferred_bytes, current_file（文件夹导入 / 离线下载当前条目）, imported_count, skipped_count, failed_count, status(pending|running|done|failed|canceled), error, result（完成后为 MountTransferResult / OfflineResult JSON）, source_type(magnet|http|torrent，离线任务), source（原始链接），progress（离线下载 0-100），downloader(aria2|qbittorrent), created_at, updated_at, started_at, finished_at`。

**执行语义**：
- 入队时同步完成远端 `StatMount` 探测（名称 / 大小 / 是否文件夹）、目标目录归属与隐私门禁（import）、同名冲突与单文件上限（export）等校验，错误立即返回；传输过程中的失败（配额不足、远端读取中断等）记录在任务 `error`，不自动重试。
- 执行核心复用 `ImportMountPath / ExportFileToMount`（完整上传管线：临时文件 + SHA-256 + 内容寻址去重 + 配额 + 审计 `file.import_mount` / `storage.export_mount_file`，审计 IP/UA 取入队请求元信息）。
- 进度回调按 ≥800ms 节流落库（`transferred_bytes / current_file / imported_count / skipped_count / failed_count`）；单文件按字节百分比展示，文件夹按已导入文件数 + 当前条目展示。
- 取消通过 context 中断流式读写（`progressReader` 每个数据块检查取消信号）；进程退出遗留的 `running` 任务在下次启动时重置为 `pending` 重新执行（导入冲突策略保证幂等安全）。
- 已结束记录由 `purge_history` 周期任务按 30 天保留期清理（见 [03 §3.12](./03-数据库设计.md)）。

### 3.15 离线下载 `/offline`（2026-12-31，参考 Cloudreve + aria2 / qBittorrent）

管理员在管理后台开启并配置 aria2 或 qBittorrent 任意一个下载器后，拥有独立权限 `offline:use` 的用户可创建离线下载任务；服务端下载完成后自动导入用户「全部文件」，任务进度统一显示在传输列表（`/transfers`，`type=offline`）。框架与使用说明详见 [13-离线下载设计与使用](./13-离线下载设计与使用.md)。

| 方法 | 路径 | 权限点 | 说明 |
|---|---|---|---|
| GET | /offline/availability | 登录即可 | 返回 `{enabled, configured, available, downloader, supports_http, supports_magnet, supports_torrent}`；`available = enabled && configured`；qBittorrent 支持磁力 / 种子、`supports_http=false` |
| POST | /offline/tasks | offline:use | 创建离线下载任务。JSON：`{source_type:"magnet"|"http", source, parent_id?, conflict?}`；种子使用 `multipart/form-data`：字段 `source_type=torrent`、`torrent`（或 `file`）种子文件、`parent_id`、`conflict`（`rename`|`overwrite`|`skip`，默认 `rename`）；请求体上限约 4 MiB、种子 ≤2 MiB。返回 `TransferDTO`（`type=offline, status=pending`） |
| POST | /admin/settings/offline/test | setting:manage | 使用**已保存**的离线下载配置测试连接 → `{downloader, version}`；未配置 / 连接失败返回 `81002` / `81003` |

**错误码**：`81001` 离线下载功能未开启；`81002` 未配置可用下载器；`81003` 下载器请求失败；`81004` 当前下载器不支持来源类型（如 qBittorrent 收到 HTTP）；`81005` 来源格式非法（磁力需 `magnet:?` 且含非空 `xt`，HTTP 需 http/https 主机，种子需合法 bencode 且含 `info.name`）。普通用户默认无 `offline:use` 权限，接口返回 403 / `30002`；管理员需在角色权限矩阵中授权（内置 `admin` 角色自动拥有）。目标文件夹不存在 / 非本人返回 `30001`，隐私空间锁定返回 `70001`。

**管理后台设置字段（`GET|PUT /admin/settings`）**：`offline_enabled`（默认 false）、`offline_downloader`（`aria2` 默认 | `qbittorrent`）、`offline_aria2_rpc_url`、`offline_aria2_secret`（只写，返回 `offline_aria2_secret_set`）、`offline_qbittorrent_url`、`offline_qbittorrent_username`、`offline_qbittorrent_password`（只写，返回 `offline_qbittorrent_password_set`）、`offline_download_dir`（可选临时下载目录）。密钥 / 密码 AES-GCM 加密落库；提交空串表示保留原值。开启时强制校验所选下载器配置完整（aria2 需 RPC 地址，qBittorrent 需 WebUI 地址）。

**任务执行语义**：
- 入队校验开关、配置、权限、来源格式、目标文件夹与隐私门禁后写 `transfer_tasks(type=offline, status=pending)`，后台 worker（2 秒轮询 + wake 通道）提交到下载器并记录 `external_id`（aria2 GID / qBittorrent hash）、`source`（种子内容 Base64 存 `torrent_data`，成功 / 失败后清空）。
- 轮询下载进度刷新 `progress / transferred_bytes / size / current_file / name`；下载完成后 `current_file` 标记「正在导入到网盘...」，复用上传管线导入全部文件（`Uploads.SaveStream`，审计动作 `file.offline_import`）；单文件直接写入目标文件夹，多文件种子创建一个根文件夹并还原子目录结构；冲突策略与导入一致（rename / overwrite / skip）。完成后尽力清理本机临时下载文件并调用下载器 Cleanup；`result` 为 `OfflineResult`：`name,size,is_dir,file,imported_count,skipped_count,failed_count,errors,downloader`。
- 成功后写审计 `offline.complete`；创建 / 取消 / 重试 / 失败分别写 `offline.create / cancel / retry / failed`；测试连接写 `setting.offline_test`。下载失败 / 下载器 GID 丢失置 `failed` 并记录 `error`，可从传输列表重试（重试重新校验权限、开关与配置）。
- `ClaimNext` / `RecoverStale` 仅处理 `import / export` 任务；离线任务由 `OfflineService` 独占调度，进程重启时遗留的 running 且无 external_id 的任务自动复位重新提交。

## 4. 关键流程

### 4.1 登录与无感刷新
```mermaid
sequenceDiagram
  participant C as 前端
  participant S as 服务端
  C->>S: POST /auth/login {username,password}
  S-->>C: {access(30m), refresh(7d), user}
  Note over C: axios 拦截器缓存 access
  C->>S: GET /files (Bearer access)
  S-->>C: 401 token 过期
  C->>S: POST /auth/refresh {refresh}
  S-->>C: 新 access + 新 refresh(轮换,旧作废)
  C->>S: 重放原请求
```
- 单飞刷新 + 请求队列避免并发刷新；refresh 重用 → 整族吊销。

### 4.2 分片上传（秒传 / 去重 / 断点）
```mermaid
sequenceDiagram
  participant C as 前端
  participant S as 服务端
  participant D as 存储驱动
  C->>C: 计算 SHA-256(大文件分块哈希)
  C->>S: POST /uploads/instant {sha256,size,...}
  alt 命中
    S-->>C: {instant:true, file}（复用对象/引用+1）
  else 未命中
    C->>S: POST /uploads/init
    S-->>C: {session_id, chunk_size, total_chunks, uploaded:[...]}
    loop 并发未传分片
      C->>S: PUT /uploads/:sid/parts/:i (binary)
      S->>D: 写临时分片
      S-->>C: {part:i, ok}
    end
    C->>S: POST /uploads/:sid/complete
    S->>D: 合并→算 SHA-256 校验 size；去重命中复用,否则落原始字节
    S->>S: 建 files 元数据 + 扣配额
    S-->>C: {file}
  end
```
- 断点续传：刷新后 `GET /uploads/:sid` 取已传分片，仅补缺失。
- **M2 实现说明**：秒传 / 去重命中口径为「同策略 + 同 sha256 + 同 size 的 files 元数据（含回收站）+ 物理对象存在」；同名冲突策略 `rename / overwrite / skip` 由 `instant` 与 `complete` 的 `conflict` 字段指定（默认 `rename`）；`complete` 幂等（重复调用返回同一文件）。
- S3 直传：init 返回各分片预签名 PUT URL，前端直传，complete 携 ETag 由服务端 CompleteMultipart（见 [06](./06-存储与文件系统设计.md)）。
- **缩略图异步生成**：开关开启后上传 / 秒传的图片在事务内写 `thumbnail_status=pending`，提交后入队 `thumbnail` 后台任务生成 ≤50KB JPEG 并更新记录为 `ready`；不阻塞上传，失败置 `failed` 不影响文件；物理内容仍为原始字节（不加密 / 不修改）。

### 4.3 公开分享访问
```mermaid
sequenceDiagram
  participant V as 访客
  participant S as 服务端
  V->>S: GET /public/shares/:token
  S-->>V: {name,kind,need_password,expired?}
  alt 需密码
    V->>S: POST /public/shares/:token/unlock {password}
    S-->>V: {share_token(短时效)}
  end
  V->>S: GET /public/shares/:token/files (X-Share-Token)
  S-->>V: 文件列表
  V->>S: GET .../download/:file_id
  S-->>V: 真实文件流（内联 / attachment，RFC5987 文件名）
  S->>S: 计数 + 审计 + 超限拦截
```
> **M4 实现备注**：解锁返回的 `share_token` 为 `shareID:exp:fp.HMAC` 格式（有效期 2 小时，`fp` 取分享密码哈希 SHA-256 前 8 字节十六进制，密码修改或移除后旧令牌失效）；`download` 采用条件 UPDATE 原子占用下载次数，`preview` / `content` 不占用次数但校验 `allow_preview`；下载 / 预览响应支持 Range 与内联 / 附件头。

### 4.4 隐私空间解锁（门禁）
```mermaid
sequenceDiagram
  participant C as 前端
  participant S as 服务端
  C->>S: POST /privacy/unlock {file_id,password}
  S->>S: Argon2id 校验 verifier + 限流
  S-->>C: {unlock_token(15m,作用域=file_id子树)}
  C->>S: GET /files?parent_id=... (X-Privacy-Token)
  S->>S: 校验令牌作用域覆盖该子树
  S-->>C: 内容（明文原文件）
  Note over C,S: 超时/关页/手动 → 令牌失效自动上锁
```
> **M5 实现备注**：`unlock_token` 为自定义 `uid:folder:version:iat:exp.HMAC` 结构（非标准 JWT，HMAC 密钥域 `privacy-unlock:`，默认 TTL 15 分钟、最大会话 2 小时）；后端在响应头返回 `X-Privacy-Token`，前端存 `sessionStorage` 并在每次请求注入请求头，临近过期时后端响应头回写续期令牌。令牌版本与 `privacy_folders.token_version` 比对，上锁 / 改密 / 管理员重置都会使旧令牌失效（`70004`）；密码明文不落库、不写日志。隐私子树内文件下载仍校验 `X-Privacy-Token`，ZIP 打包要求子树已解锁。

## 5. 实时通道（可选 P1）
- 上传进度靠前端 XHR `onUploadProgress`；服务端任务状态（打包/迁移/清理）可用 **SSE** `GET /api/v1/events` 推送，避免 WebSocket 依赖。
- **即时聊天 WebSocket（M8 已实现，2026-12-30）**：`GET /api/v1/chat/ws?ticket=<一次性ticket>`，握手后协议为 JSON 文本帧，信封 `{v:1,type,ts,data}`。单实例进程内 Hub；每用户最多 5 条并发连接（超限向最旧连接发 `auth.expired` 并踢出，客户端退避后自动重连）；每 30s 服务端 Ping，每 5 分钟复核登录会话 / 刷新令牌族 / 账号状态 / 聊天开关 / `chat:read` 权限，失效发 `auth.expired` 并关闭；WS 上行 `message.send` 强制 `chat:write`（与 REST 等价，越权返回 `error`/`30002`）；单帧读取上限 64KB，发送缓冲 64 条，慢连接直接剔除；客户端断线按 1s→30s 指数退避重连，重连后以 `after_id` 补齐缺失消息，网络恢复 / 标签页重新可见时立即重连（`resume`）。详见 [12-即时聊天功能可行性分析](./12-即时聊天功能可行性分析.md)。
- 打包下载：小批量流式 `application/zip`；大批量转 tasks 异步，完成 SSE 通知 + 临时链接。