# Lumina

自托管多用户图床，图库优先。后端是 Go API 和 asynq 后台任务，前端用 Next.js 15，数据存 PostgreSQL 16 与 Redis 7，图片处理交给 imgproxy，Caddy 负责反代并自动签发 HTTPS 证书，整体用 Docker Compose 一键部署。图片可存本地磁盘、Cloudflare R2，或在后台添加的多个 S3 兼容存储。另外提供分片断点续传、SHA-256 秒传与物理去重、AI 识图打标、动态水印、WebDAV 挂载，常用上传客户端可直接对接。

**当前版本：1.0.0**（`GET /api/health` 返回 `"version":"1.0.0"`）· [MIT License](LICENSE)

---

## 目录

- [功能特性](#功能特性)
- [快速开始](#快速开始)
- [手动部署（Docker Compose）](#手动部署docker-compose)
- [配置](#配置)
- [运维命令](#运维命令)
- [客户端与 API 集成](#客户端与-api-集成)
- [本地开发](#本地开发)
- [项目结构](#项目结构)
- [安全说明](#安全说明)
- [许可证](#许可证)

---

## 功能特性

### 上传与处理

- 上传入口：拖拽、点击选择、粘贴剪贴板（Ctrl/Cmd + V）、URL 远程拉取；按 `U` 键打开上传窗口，Ctrl/Cmd + K 打开命令面板。
- 上传前可以裁剪、旋转 90°、压缩（可调质量）、转换为 WebP，也可以套用水印预设。
- 浏览器会先计算 SHA-256：本人已有同一张有效图片时直接秒传；其他情况仍要上传文件，内容校验通过后在全局复用同一份物理文件。
- 小文件由浏览器直传，大文件自动分片上传，可断点续传。
- 可选无损剥离 JPEG 的 GPS/EXIF（APP1）信息，不重新编码像素。
- 上传时就能设置相册、可见性、有效期（永久 / 1 小时 / 24 小时 / 7 天）和自定义短链别名。
- 复制链接支持多种格式：直链、Markdown、带链接的 Markdown、HTML、BBCode、WebP 优化链接。
- 缩略图和格式转换由 imgproxy 完成，地址经过签名，按浏览器支持自动输出 WebP/AVIF 并去除元数据；图片加载前先显示 ThumbHash 占位图。
- 可以按需生成签名处理链接，支持缩放、裁剪、格式、质量、模糊、旋转、水印。
- 动态水印：可预设文字或图片水印（位置、透明度、平铺可调），通过 `/raw/{code}/watermark` 实时输出带水印的图片。

### 存储

- 两种内置存储：本地磁盘（`LOCAL_*`）和 Cloudflare R2 / S3 兼容存储（`R2_*`）。
- 智能路由：超过阈值的文件（默认 5 MB）自动存到外部存储。
- 在后台「存储管理」可以添加多个存储策略，支持 AWS S3 / 通用 S3、Cloudflare R2、阿里云 OSS、腾讯云 COS、MinIO、Backblaze B2，并能在线测试上传、读取、删除。
- 迁移图片不影响原有外链：可以在图片详情里单张迁移，也可以在画廊里批量迁移。
- 替换原图后，原有外链保持不变。
- 后台任务每 5 分钟清理一次，范围包括：过期图片、回收站中超过 30 天的图片、已无引用的物理文件、过期的分片会话，以及未完成的直传留下的暂存文件。

### 管理与分享

- 画廊：等高行瀑布流排版，可按文件名或标签搜索；批量操作包括可见性、移动相册、标签、迁移、复制外链、AI 分析和打包 ZIP 下载。
- 回收站与星标收藏。
- 相册支持多级嵌套，可以把相册移到其他父相册下（会阻止循环引用），也可以给相册设置访问密码。
- 图片详情面板：
  - 修改所属相册和有效期（阅后即焚）；
  - 查看 EXIF 拍摄参数、二维码；
  - 生成限时签名链接；
  - AI 识图、找相似图片；
  - 迁移存储、替换原图、下载原图。
- 分享与浏览页面：单图分享页 `/i/{code}`、相册分享页 `/a/{slug}`、个人主页 `/u/{username}`（用户需自行开启），以及展示公开图片的探索广场 `/explore`；单图分享页支持点赞。
- 数据统计：个人浏览量与趋势；管理员可查看全站概览。

### 安全与权限

- 可见性分四种：公开、仅凭链接、私密、密码保护；再加上有效期（阅后即焚），到期后链接失效，文件由后台清理。
- 限时 HMAC 签名直链，有效期默认 60 分钟，最长 30 天。
- 防盗链：Referer 可设白名单或黑名单，可拦截空 Referer；另有 IP 黑名单。
- 账号安全：
  - TOTP 两步验证；
  - 查看和撤销登录会话；
  - 通过邮箱验证码找回密码；
  - 可选 GitHub / Google OAuth 登录。
- 角色策略矩阵按角色设置：存储配额、单文件上限、每分钟上传上限、月度上传上限、默认存储引擎、是否先审后发。
- 内容审核：先走审核 Webhook，没有配置时进入人工审核队列，或按策略自动放行；封禁图片时会按 SHA-256 拉黑该文件，并可自动刷新 Cloudflare 缓存。
- 注册控制：可以关闭注册、要求邀请码，或者允许游客上传（可限制游客图片的最长有效期）。
- 后台管理操作会写入审计日志。

### AI

- 兼容 OpenAI 的视觉模型接口（`/chat/completions`），可接 OpenAI、Gemini、Qwen-VL、Ollama 等，自动生成中文描述和标签。
- 找相似图片：按主色调、宽高比和共同标签综合排序。
- 画廊批量 AI 分析，每批最多 50 张，可只重试失败的图片。

### 生态集成

- 兼容的上传客户端：ShareX（提供 `.sxcu` 下载）、PicGo / PicList / Typora、uPic、cURL / CI，以及 Lsky Pro v2 协议。
- 其他接入方式：WebDAV 挂载、随机图 API、Chrome / Edge 右键转存扩展。
- 上传事件 Webhook（`UPLOAD_WEBHOOK_URL`）。
- 消息推送：Telegram、飞书、钉钉、企业微信、通用 JSON Webhook，可设置 HMAC 签名密钥。

### 多端与 PWA

- 自适应布局：桌面端是侧边栏，平板端是窄图标栏，手机端是底部 Tab，并适配触控手势。
- 可安装的 PWA：
  - 以独立窗口运行，适配刘海和底部手势区（safe-area）；
  - 提供自适应图标（maskable）和光圈 Logo；
  - 桌面快捷方式可直达图库、相册、探索、统计。

---

## 快速开始

### 系统要求

- Linux 服务器（x86_64 / ARM64），能运行 Docker 和 Docker Compose v2 插件。
- 内存建议 4 GB 以上。安装时要在本机构建 Go 和 Next.js 镜像，内存低于 4 GB 时安装脚本会警告：首次构建可能超过 10 分钟，还可能因内存不足被系统终止。
- 域名模式需要 80 和 443 端口可用；IP 模式默认使用 8380 端口。

### 一键安装（推荐）

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/vmenzo/Lumina/main/install.sh)
```

安装脚本依次完成：

1. 检查依赖，缺少 curl、git 时自动安装；缺少 Docker 时会先询问，再通过 get.docker.com 安装。
2. 拉取源码到安装目录，默认 `/opt/lumina`，可用 `LUMINA_DIR` 修改。
3. 选择部署模式：
   - **域名模式**：Caddy 自动签发证书，全站 HTTPS；可以另设一个独立的 CDN 域名。
   - **IP / 专属端口模式**：使用明文 HTTP，默认端口 8380，适合放在 1Panel、宝塔、Nginx 等反代后面。脚本会提示明文传输的风险。
4. 设置管理员账号；可选配置 R2 / S3 外部存储。
5. 生成 `.env`（权限 600）：自动生成随机密钥和数据库/Redis 密码。已有配置会先备份为 `.env.bak.<时间>`，有效的旧密钥原样保留，无效的重新生成。
6. 依次构建 API 和 Web 镜像并启动，然后等待 `/api/ready` 就绪（最多 300 秒）。

### 管理员账号

- 安装成功后，终端会显示访问地址、管理员用户名和密码。这些信息只显示一次，之后可在安装目录的 `.env` 里查看 `ADMIN_PASSWORD`。
- 管理员账号只在第一次启动、数据库为空时创建，密码长度须为 12–72 字节。之后修改 `.env` 不会重置已有管理员的密码，请在个人中心修改。

可选环境变量：`LUMINA_DIR`（安装目录）、`LUMINA_REPO`（自定义仓库地址）、`LUMINA_BRANCH`（拉取分支，默认 `main`）。

---

## 手动部署（Docker Compose）

Compose 包含以下服务：`postgres`、`redis`、`imgproxy`、`api`、`worker`、`web`、`caddy`。只有 Caddy 对外暴露端口。

| 文件 | 用途 |
| --- | --- |
| `deploy/docker-compose.yml` | 主编排文件；Caddy 监听 `HTTP_PORT`（默认 8380）和 `HTTPS_PORT`（默认 443） |
| `deploy/Caddyfile` | 域名模式：分别配置 `APP_DOMAIN` 和 `CDN_DOMAIN` 两个站点，自动启用 HTTPS |
| `deploy/docker-compose.local.yml` | IP 模式覆盖文件：只暴露 `HTTP_PORT`，并换用 `Caddyfile.local`（需要支持 `!override` 的 Compose 版本） |
| `deploy/Caddyfile.local` | IP 模式：单个 `:80` 站点，只走 HTTP |
| `deploy/docker-compose.test.yml` | 集成测试用的临时 PostgreSQL / Redis，只绑定 127.0.0.1 |

```bash
git clone https://github.com/vmenzo/Lumina.git && cd Lumina
make init        # 等同于 bash scripts/init-env.sh：由 .env.example 生成 .env，并写入随机密钥和管理员密码
vi .env          # 按需修改域名、公开地址、存储等配置
make up          # 域名模式（deploy/docker-compose.yml + Caddyfile）
make up-local    # 或者 IP / HTTP 模式（叠加 docker-compose.local.yml + Caddyfile.local）
grep ADMIN_PASSWORD .env   # 查看管理员初始密码
```

注意事项：

- **域名模式**：Caddy 自动签发证书需要 80 端口，请把 `HTTP_PORT` 设为 `80`。不打算单独使用 CDN 域名时，设置 `CDN_DOMAIN=:8088`，并让 `CDN_PUBLIC_URL` 与 `APP_PUBLIC_URL` 保持一致。
- **IP 模式**：设置 `APP_DOMAIN=:80`，把 `APP_PUBLIC_URL` 和 `CDN_PUBLIC_URL` 设为 `http://<IP>:<HTTP_PORT>`。这样之后用 `install.sh` 运维时，也会自动识别为 IP 模式。
- 缺少 `ADMIN_PASSWORD`、`POSTGRES_PASSWORD`、`REDIS_PASSWORD`、`JWT_SECRET`、`LOCAL_SIGN_SECRET`、`DATA_ENCRYPTION_KEY` 中任何一个，Compose 都会拒绝启动。
- 数据库结构由 API 和 worker 在启动时自动迁移：按版本号依次执行 `apps/api/migrations/NNNN_*.sql`，每个文件在单独事务中执行并在 `schema_migrations` 记录校验和；已执行过的迁移文件被改动时，API 和 worker 拒绝启动。
- 数据存放位置：
  - 本地图片：仓库根目录下的 `data/uploads/`；
  - PostgreSQL、Redis、Caddy 的数据：Docker 卷 `pg_data`、`redis_data`、`caddy_data`、`caddy_config`。

请求路由：

| 路径 | 转发到 |
| --- | --- |
| `/api/*`、`/raw/*`、`/webdav*` | API |
| `/img/*` | imgproxy |
| 其余路径 | Web 前端 |

CDN 域名主要用于 `/img/*` 和 `/raw/*` 图片链接，其余路径转发到 API；会去掉 `Set-Cookie`，并允许跨域访问。

---

## 配置

### 环境变量（`.env`）

完整列表见 [`.env.example`](.env.example)。

| 变量 | 说明 |
| --- | --- |
| `HTTP_PORT` / `HTTPS_PORT` | Caddy 对外端口，默认 `8380` / `443` |
| `APP_DOMAIN` / `CDN_DOMAIN` | Caddy 站点地址。域名模式填域名；IP 模式下 `APP_DOMAIN=:80` |
| `APP_PUBLIC_URL` / `CDN_PUBLIC_URL` | 对外访问的站点地址，只写协议、主机和端口，不带路径或查询参数 |
| `ADMIN_USERNAME` / `ADMIN_EMAIL` / `ADMIN_PASSWORD` | 首次启动时创建的管理员。密码须 12–72 字节，不能用示例值 |
| `JWT_SECRET` / `LOCAL_SIGN_SECRET` | 登录令牌和本地签名链接的密钥，至少 32 字符、两者不同、不能用示例值，否则 API 拒绝启动 |
| `DATA_ENCRYPTION_KEY` | 必填，32 字节随机密钥（64 位十六进制或 base64），用于加密数据库中后台保存的第三方凭据（存储 Secret Key、AI Key、SMTP 密码、推送 Webhook）。缺失或格式错误时 API 和 worker 拒绝启动；脚本只在缺失时生成，不会覆盖已有值。**丢失后已保存的凭据无法恢复**，只能在后台重新填写 |
| `DATA_ENCRYPTION_KEYS_OLD` | 可选，轮换用的旧密钥（逗号分隔，仅用于解密）。把旧 `DATA_ENCRYPTION_KEY` 移到这里并换上新密钥，凭据下次在后台保存时改用新密钥加密 |
| `POSTGRES_DB` / `POSTGRES_USER` / `POSTGRES_PASSWORD` | 数据库名、用户、密码 |
| `POSTGRES_*_ENCODED` | 上面三项 URL 编码后的值，由脚本自动生成；手动维护且含特殊字符时需自行填写 |
| `REDIS_PASSWORD` | Redis 密码 |
| `LOCAL_ENABLED` / `LOCAL_STORAGE_PATH` | 是否启用本地存储，以及容器内的存储路径（默认 `/data/uploads`） |
| `R2_ENABLED`、`R2_ENDPOINT`、`R2_BUCKET`、`R2_ACCESS_KEY_ID`、`R2_SECRET_ACCESS_KEY`、`R2_PUBLIC_URL`、`R2_ACCOUNT_ID` | 内置的 Cloudflare R2 / S3 兼容存储 |
| `SMART_ROUTE_THRESHOLD_MB` | 智能路由阈值，超过此大小存到 R2，默认 `5` |
| `IMAGE_DECODE_MEMORY_MB` | 可选，进程内并发图片解码（元数据提取、水印渲染）的像素内存总预算，API 和 worker 各自计算，默认 `512`。预算占满时请求最多排队 15 秒，随后返回 `503` 和 `Retry-After`；单张图片超过预算时独占运行 |
| `IMGPROXY_KEY` / `IMGPROXY_SALT` | imgproxy 签名密钥，须为偶数长度的十六进制，至少 32 位 |
| `CF_ZONE_ID` / `CF_API_TOKEN` | 可选，封禁图片时刷新 Cloudflare 缓存 |
| `MODERATION_WEBHOOK_URL` / `MODERATION_WEBHOOK_SECRET` | 可选，异步内容审核 Webhook |
| `UPLOAD_WEBHOOK_URL` / `UPLOAD_WEBHOOK_SECRET` | 可选，上传事件 Webhook |
| `GITHUB_CLIENT_ID` / `GITHUB_CLIENT_SECRET`、`GOOGLE_CLIENT_ID` / `GOOGLE_CLIENT_SECRET` | 可选，OAuth 登录 |
| `AI_API_BASE` / `AI_API_KEY` / `AI_MODEL` | AI 识图的初始配置（后台保存过配置后以后台为准） |
| `SMTP_HOST` / `SMTP_PORT` / `SMTP_USER` / `SMTP_PASS` / `SMTP_FROM` | 邮件服务的初始配置（后台保存过配置后以后台为准） |
| `BACKUP_RCLONE_REMOTE` | 可选，不在 `.env.example` 中。设置后，`install.sh backup` 会用 rclone 把备份同步到该远端 |

`bash install.sh update` 会先自动修复缺失或无效的密钥，再启动新版本；直接执行 `docker compose up` 不会修复。注意，重新生成 `JWT_SECRET` 会让现有登录会话失效。

### 管理后台

以下各项在「管理后台」中配置，保存在数据库里，即时生效，无需重启。

| 页面 | 内容 |
| --- | --- |
| 概览与队列 | 用户、图片、物理对象数、去重节省的空间、各存储占用、浏览量、待审核数量 |
| 用户管理 | 用户列表及账号状态管理 |
| 角色策略矩阵 | 每个角色的配额、单文件上限、每分钟上传上限、月度上传上限、默认存储引擎（smart / local / r2）、是否先审后发 |
| 审核队列 | 人工放行或封禁待审图片 |
| 邀请码 | 批量生成邀请码，查看使用次数 |
| 站点与防盗链 | 站点名称、副标题、公告、备案号；是否开放注册、是否需要邀请码、是否允许游客上传、游客图片最长有效期；防盗链与 IP 黑名单；消息推送 |
| AI 配置 / SMTP 邮件 / 存储管理 | 见下文 |
| 审计日志 | 查看管理操作记录 |

#### AI 配置

1. 填写以下三项：
   - OpenAI 兼容接口的基础地址，例如 `https://api.openai.com/v1`；
   - 支持图片输入的模型名称；
   - API 密钥。
2. 打开 AI 分析开关并保存。
- 「测试连接」用当前表单内容，向模型发送一张自动生成的图片，会区分密钥、权限、模型、限流、网络等错误。测试不保存配置、不发送用户图片，但可能产生少量模型调用费用；测试通过后仍需点击保存。
- 后台从未保存过配置时，使用 `.env` 中的 `AI_*`，此时只要密钥不为空就默认启用。后台配置优先于环境变量。
- 密钥不会回显。留空表示保留原密钥；勾选「清除」会删除密钥，适用于不需要认证的本地兼容服务。
- 关闭 AI 时只生成基础特征标签（文件名、尺寸、颜色）。开启后如果模型调用失败，会明确报错，不会悄悄退回基础标签。
- 批量 AI 分析：
  - 默认跳过已有描述或 AI 标签的图片；
  - 新标签与现有标签合并去重，失败不会覆盖原内容；
  - 不创建后台任务，分析过程中请停留在当前页面。

#### SMTP 邮件

用于发送找回密码的验证码。

- 需要填写：服务器、端口、账号、密码或授权码、发件人地址。
- 加密方式默认自动选择：465 端口用 TLS，其他端口要求 STARTTLS；也可以手动指定。无需认证的内网邮件服务可以选择不加密，但不允许在未加密的连接上发送账号密码。会校验 TLS 证书。
- 「发送测试邮件」用当前表单真实发信，不保存配置；页面会区分连接、TLS、认证、发件人、收件人等错误。
- 后台从未保存过配置时，使用 `.env` 中的 `SMTP_*`。密码不会回显，留空表示保留原密码。发件人留空时使用账号邮箱。
- 找回密码规则：
  - 验证码 30 分钟内有效；
  - 同一账户每 60 秒最多发送一次；
  - 每个验证码最多校验 5 次。
- 改密码后旧凭证的处理：
  - 通过邮箱重置密码：所有网页会话和 API Token 都会失效；
  - 在个人中心修改密码：保留当前网页登录，撤销其他会话和 API Token。

#### 存储管理

- 可以添加、编辑、启用或停用 S3 / R2 / OSS / COS / MinIO / B2 存储策略，并设置 Region、默认外部策略和智能路由阈值。
- 策略标识为 1–16 位，创建后不能修改。密钥不会回显，编辑时留空表示保留。
- 「测试上传 / 读取 / 删除」会往桶里写入一个随机测试对象，读回比对后删除，不保存配置。使用浏览器直传时，需要在桶上配置 CORS，允许本站来源发起 PUT 请求。
- 停用策略只会阻止新上传和迁入，已有图片仍可读取和迁出。
- 删除策略前必须先取消默认并停用。只要还有图片、上传会话或角色默认配置在引用，就不能删除策略，也不能修改 Endpoint / Bucket / Region。需要换地址时，请新建策略再迁移。
- 通过 `.env` 配置的 `r2` 始终指向原来那个存储，不会随默认策略切换。
- 后台添加的外部桶不会共享给 imgproxy，这些图片的缩略图和格式转换链接会直接返回原图。

#### 上传限流与游客有效期

- **每分钟上传上限**：
  - 适用于所有上传入口：普通上传、直传预检、分片初始化、远程拉取、Lsky 兼容接口、WebDAV 写入、替换原图；
  - 同一账号的网页会话和 API Token 共用额度，游客按客户端 IP 计算；
  - 超出后返回 HTTP 429 和 `Retry-After`；
  - Redis 不可用时，新上传返回 503。
- **游客图片最长有效期**：
  - 范围 1–8760 小时，默认 24 小时；
  - 只对之后新建的游客图片生效，包括秒传；
  - 游客可以选更短的期限，但不能延长；
  - 图片过期前，响应带 `no-store`，避免浏览器缓存延长访问时间。

---

## 运维命令

在安装目录（默认 `/opt/lumina`）执行：

```bash
bash install.sh install                 # 全新安装，或交互式重新配置（不带参数时默认执行此项）
bash install.sh update [--skip-backup]  # 先备份，再拉取最新代码、重建并启动（保留 .env 和数据卷）
bash install.sh backup [--quiet] [--retain 天数]  # 备份到 backups/，默认清理 7 天前的旧备份
bash install.sh cron-backup [enable|status|disable]  # 开启、查看或关闭每日定时备份
bash install.sh status                  # 查看容器状态
bash install.sh logs                    # 实时查看日志
bash install.sh restart                 # 重启全部服务
bash install.sh stop                    # 停止全部服务
bash install.sh uninstall               # 移除容器，并询问是否同时删除数据库卷
bash install.sh --help
```

**备份**：每次备份生成以下文件，权限均为 600：

- `lumina_db_*.sql`：PostgreSQL 导出；
- `lumina_uploads_*.tar.gz`：本地图片；
- `lumina_env_*`：`.env` 副本；
- `lumina_redis_*.tar.gz`：Redis 数据；
- `lumina_caddy_*.tar.gz`：Caddy 数据，含 TLS 证书和私钥。

备份中包含数据库全量数据和 TLS 私钥，请妥善保管。数据库里的存储、AI、SMTP、推送密钥已用 `DATA_ENCRYPTION_KEY` 加密，而该密钥只在 `.env`（及其备份 `lumina_env_*`）中：请把它另存一份到安全的地方，丢失后这些凭据无法恢复。配置了 `BACKUP_RCLONE_REMOTE` 后，会同步一份到远端。只需要导出数据库时，可以用 `make backup-db`。

**卸载**：`uninstall` 会保留本地的 `data/uploads`。即使选择删除数据卷，图片目录也需要手动删除。

**升级**：推荐用 `bash install.sh update`，它会先备份，再拉取代码并重建；新的数据库迁移在启动时自动执行。回退到旧版本前请先恢复升级前的数据库备份：数据库包含旧版本不认识的迁移时，旧版本会拒绝启动。

**健康检查**：

- `GET /api/health`：存活探针，返回版本号，不检查数据库；
- `GET /api/ready`：同时检查 PostgreSQL 和 Redis，异常时返回 503。

---

## 客户端与 API 集成

### API Token

在「API 令牌」页面（`/tokens`）创建令牌：

- 令牌以 `lum_` 开头，只在创建时显示一次，可以设置有效天数。
- 网页创建的令牌带 `upload` 和 `read` 两个权限范围。`admin` 范围只有管理员能通过 API 申请。
- 调用 API 时，用请求头 `X-API-Token: lum_xxx` 或 `Authorization: Bearer lum_xxx` 携带令牌。

| 权限范围 | 可用接口 |
| --- | --- |
| `upload` | 所有上传接口、`POST /api/v1/assets/{id}/replace`、WebDAV 写入和删除 |
| `read` | `/api/v1/me`、`/assets`、`/albums`、`/tokens`、`/watermarks`、签名链接和处理链接、相似图片、WebDAV 读取 |
| `admin` | `/api/v1/admin/*`，仅限管理员账号的令牌 |

修改资料、管理图片和相册、管理令牌等其他操作，只能在网页登录状态下进行，API Token 无法调用。

### 上传接口

| 用途 | 接口 |
| --- | --- |
| 通用上传（表单字段 `file`，返回 `data.url`） | `POST /api/v1/upload` |
| Lsky Pro v2 兼容 | `POST /api/v1/lsky/upload`（`Authorization: Bearer lum_xxx`） |
| 远程 URL 拉取 | `POST /api/v1/upload/remote` |
| 直传 | `POST /api/v1/upload/precheck` → `PUT` 上传文件 → `POST /api/v1/upload/complete` |
| 分片上传 | `POST /api/v1/upload/chunked/init` → `PUT /api/v1/upload/chunked/{id}/part/{n}` → `POST /api/v1/upload/chunked/{id}/complete` |

```bash
curl -X POST "https://img.example.com/api/v1/upload" \
  -H "X-API-Token: lum_xxx" \
  -F "file=@photo.jpg"
```

`/tokens` 页面会根据当前站点地址，直接生成以下客户端的配置：

- PicGo / PicList / Typora
- Lsky Pro v2
- ShareX（可下载 `.sxcu` 文件）
- uPic（macOS）
- cURL

### WebDAV

- 地址：`https://<站点>/webdav/`
- 账号：登录用户名或邮箱。
- 密码：账号密码。开启两步验证的账号必须用 API Token 作密码。
- 支持的方法：`PROPFIND`、`GET`、`HEAD`、`PUT`、`DELETE`。
- 同一 IP 连续认证失败 10 次后，会被临时锁定 10 分钟。

### 随机图 API

`GET /api/v1/random` 从已通过审核、未过期的公开图片中随机取一张，默认 302 跳转到图片地址。

| 参数 | 作用 |
| --- | --- |
| `album=<相册 slug>` | 只从指定相册中选 |
| `tag=<标签>` | 只选带该标签的图片 |
| `format=json` | 返回 JSON，不跳转 |

### Chrome / Edge 扩展

在任意网页右键点击图片即可转存到 Lumina，并自动复制直链或 Markdown。安装步骤：

1. 打开 `chrome://extensions`，开启「开发者模式」。
2. 点击「加载已解压的扩展程序」，选择 `extensions/chrome-extension` 目录。
3. 点击扩展图标，填入站点地址和 API Token。

---

## 本地开发

开发环境需要 **Go 1.27** 和 **Node.js 24**（`package.json` 中 `engines` 要求 `>=24 <25`）。

```bash
cd apps/web && npm ci && cd ../..
make check       # 依次执行 lint 和 test
```

| Make 目标 | 作用 |
| --- | --- |
| `make lint` | `gofmt` 检查、`go vet`；前端 ESLint 与 `tsc --noEmit`；`bash -n` 检查脚本语法 |
| `make test` | `go test -race ./...`；前端 `npm test`（`node --test tests/*.test.mjs`） |
| `make check` | 依次执行 `lint` 和 `test` |
| `make init` | 生成 `.env`（调用 `scripts/init-env.sh`） |
| `make up` / `make up-local` | 构建并启动（域名模式 / IP 模式） |
| `make down` / `make logs` / `make rebuild` | 停止服务 / 查看日志 / 不用缓存重新构建并启动 |
| `make backup-db` | 把 PostgreSQL 导出到 `backups/` |

依赖 PostgreSQL 和 Redis 的集成测试，在没有设置测试变量时会自动跳过。要在本地跑完整测试：

```bash
docker compose -p lumina-test -f deploy/docker-compose.test.yml up -d --wait
export LUMINA_TEST_DATABASE_URL='postgres://lumina_test:isolated_test_only@127.0.0.1:25432/lumina_test?sslmode=disable'
export LUMINA_TEST_REDIS_ADDR='127.0.0.1:26379'
make check
docker compose -p lumina-test -f deploy/docker-compose.test.yml down
```

- 测试会创建一个随机的独立 schema，结束后自动删除。请不要把测试变量指向生产数据库。
- 前端开发服务器用 `npm run dev` 启动，需要设置 `INTERNAL_API_URL` 指向 API（例如 `http://localhost:8080`）。
- 版本号在三处维护，修改时请保持一致：`apps/api/internal/version/version.go`、`apps/web/package.json`、`extensions/chrome-extension/manifest.json`。

---

## 项目结构

```text
.
├── apps/
│   ├── api/                 # Go 后端（chi、pgx/sqlc、asynq）
│   │   ├── cmd/server/      # HTTP API 入口，路由定义在这里
│   │   ├── cmd/worker/      # asynq 后台任务（清理、迁移、审核、Webhook、CDN 缓存刷新）
│   │   ├── internal/        # handlers、storage、imaging、ai、mail、security、middleware、version 等
│   │   └── migrations/      # 版本化 SQL 迁移（NNNN_name.sql），启动时自动执行
│   └── web/                 # Next.js 15 前端，含 PWA manifest 和 Service Worker
├── deploy/                  # Docker Compose 与 Caddyfile（域名 / IP / 测试）
├── extensions/chrome-extension/  # 浏览器右键转存扩展
├── scripts/init-env.sh      # 生成 .env 和随机密钥
├── tests/                   # 前端 Node 测试
├── install.sh               # 一键安装与运维脚本
├── Makefile
└── .env.example
```

---

## 安全说明

- 生产环境请使用域名模式（HTTPS）。IP 模式是明文 HTTP，登录密码、会话 Cookie、API Token 在传输中都不加密。
- 公开示例里的密钥值会被拒绝。请用 `make init` 或安装脚本生成随机密钥，并把 `.env` 和 `backups/` 的权限保持为 600。
- 图片不再公开（改为私密/密码/限时、移入回收站、删除、替换、过期或审核屏蔽）时，`/raw` 立即拒绝匿名访问；非公开图片的 `/raw` 响应一律 `private, no-store`。配置了 `CF_ZONE_ID`/`CF_API_TOKEN` 时，还会异步清除该图片的 CDN 缓存（`/raw` 短链、存储桶公开地址、imgproxy 缩略图）。以下情况无法撤回：已被下载的副本；之前签发的 imgproxy 地址没有有效期，只要原文件还在，绕过 CDN 直接请求 imgproxy 仍可访问（更换 `IMGPROXY_KEY`/`IMGPROXY_SALT` 可使全部旧地址失效）；带签名的 `/raw` 链接在有效期内仍能访问改为私密的图片；公开存储桶里的对象地址只要对象还在就能访问。

---

## 许可证

[MIT License](LICENSE) © 2026 Lumina Contributors
