#!/usr/bin/env bash
# ==============================================================================
# Lumina 一键安装与运维脚本 (Open Source · MIT License)
# 仓库地址: https://github.com/vmenzo/Lumina
# 远程一键安装:
#   bash <(curl -fsSL https://raw.githubusercontent.com/vmenzo/Lumina/main/install.sh)
# 本地运维命令:
#   bash install.sh [install|update|backup|status|logs|restart|stop|uninstall|--help]
# ==============================================================================
set -euo pipefail

REPO_URL="${LUMINA_REPO:-https://github.com/vmenzo/Lumina.git}"
REPO_BRANCH="${LUMINA_BRANCH:-main}"
DEFAULT_INSTALL_DIR="${LUMINA_DIR:-/opt/lumina}"

BOLD="\033[1m"
GREEN="\033[0;32m"
YELLOW="\033[0;33m"
CYAN="\033[0;36m"
RED="\033[0;31m"
NC="\033[0m"

info()  { echo -e "${CYAN}[INFO]${NC} $*"; }
ok()    { echo -e "${GREEN}[OK]${NC} $*"; }
warn()  { echo -e "${YELLOW}[WARN]${NC} $*"; }
err()   { echo -e "${RED}[ERROR]${NC} $*" >&2; }

SUDO=""
if [ "$(id -u)" -ne 0 ]; then
  if command -v sudo >/dev/null 2>&1; then
    SUDO="sudo"
  else
    err "请使用 root 用户或安装 sudo 后再运行此脚本。"
    exit 1
  fi
fi

# Safe interactive prompt that works even when script is piped via `curl ... | bash`
# 第 4 个参数为 "secret" 时用 read -s 不回显（密码/密钥输入用）。
tty_read() {
  local prompt="$1"
  local var_name="$2"
  local default_val="${3:-}"
  local secret="${4:-}"
  local input=""
  if [ -t 0 ]; then
    if [ "$secret" = "secret" ]; then
      read -rsp "$prompt" input || true
      echo >&2
    else
      read -rp "$prompt" input || true
    fi
  elif [ -r /dev/tty ]; then
    if [ "$secret" = "secret" ]; then
      read -rsp "$prompt" input </dev/tty || true
      echo >&2
    else
      read -rp "$prompt" input </dev/tty || true
    fi
  fi
  if [ -z "$input" ]; then
    input="$default_val"
  fi
  printf -v "$var_name" '%s' "$input"
}

gen_hex() {
  openssl rand -hex "$1" 2>/dev/null || head -c "$1" /dev/urandom | od -An -tx1 | tr -d ' \n'
}

read_existing_env() {
  local key="$1"
  local raw="" val=""
  if [ -f ".env" ]; then
    raw=$(grep -E "^[[:space:]]*(export[[:space:]]+)?${key}=" .env | head -n1 | cut -d'=' -f2- || true)
    # 去首尾空白（Compose 会忽略值前后的空格）
    val="${raw#"${raw%%[![:space:]]*}"}"
    val="${val%"${val##*[![:space:]]}"}"
    if [[ "$val" =~ ^\'(.*)\'[[:space:]]*(#.*)?$ ]]; then
      # 单引号值：取第一个 ' 到最后一个 ' 之间的内容，忽略其后的行内注释；
      # \' 即字面意义的 '。
      val="${BASH_REMATCH[1]}"
      val="$(unescape_sq "$val")"
    elif [[ "$val" =~ ^\"(.*)\"[[:space:]]*(#.*)?$ ]]; then
      # 双引号值：同上，按 Compose 转义规则还原。
      val="${BASH_REMATCH[1]}"
      val="$(unescape_dq "$val")"
    else
      # 无引号值：' #' 之后是行内注释，尾部空白去掉
      val="${val%%[[:space:]]#*}"
      val="${val%"${val##*[![:space:]]}"}"
    fi
    printf '%s' "$val"
  fi
}

# 把单引号 .env 值里的 \' 还原为 '（其余字符原样保留，Compose 单引号值是字面的）。
unescape_sq() {
  local s="$1" out="" i c
  for (( i=0; i<${#s}; i++ )); do
    c="${s:i:1}"
    if [ "$c" = '\' ] && [ "${s:i+1:1}" = "'" ]; then
      out+="'"
      i=$((i+1))
    else
      out+="$c"
    fi
  done
  printf '%s' "$out"
}

# 还原 Compose 双引号值里的转义：\\ \" \$ \n \r \t；其它 \x 原样保留。
unescape_dq() {
  local s="$1" out="" i c n
  for (( i=0; i<${#s}; i++ )); do
    c="${s:i:1}"
    if [ "$c" = '\' ] && [ $((i+1)) -lt ${#s} ]; then
      n="${s:i+1:1}"
      case "$n" in
        '\') out+='\' ;;
        '"') out+='"' ;;
        '$') out+='$' ;;
        'n') out+=$'\n' ;;
        'r') out+=$'\r' ;;
        't') out+=$'\t' ;;
        *) out+="$c"; continue ;;
      esac
      i=$((i+1))
    else
      out+="$c"
    fi
  done
  printf '%s' "$out"
}

# URL 编码（纯 bash）：除 [A-Za-z0-9._~-] 外全部转成 %XX，供 DATABASE_URL 里的密码使用。
# 注意：必须按 UTF-8 字节编码，而不是按字符码点编码——在 UTF-8 locale 下
# ${str:i:1} 取到的是多字节字符，"'$c" 得到的是码点（如 '密' -> %5BC6），
# 而 URL 要求的是 UTF-8 各字节（如 '密' -> %E5%AF%86）。因此函数内强制 LC_ALL=C，
# 使子串按字节切分。
urlencode() {
  local str="$1" out="" i c
  local LC_ALL=C
  for (( i=0; i<${#str}; i++ )); do
    c="${str:i:1}"
    case "$c" in
      [A-Za-z0-9._~-]) out+="$c" ;;
      *) printf -v c '%%%02X' "'$c"; out+="$c" ;;
    esac
  done
  printf '%s' "$out"
}

# 以 Compose .env 规则写 .env 行：默认单引号（$、#、空格等原样保留，不做插值），
# 值里的 ' 写成 \'（Compose 官方规则；旧的 shell 式 '\'' 会让 Compose 在 '
# 处截断值、余下内容报解析错）。含 "\'"（反斜杠紧跟单引号）或以反斜杠结尾的
# 值在单引号里无法无损表示（反斜杠会被当作转义吞掉），这类值改用双引号。
env_quote() {
  local v="$1"
  if [[ "$v" == *\\\'* || "$v" == *\\ ]]; then
    env_quote_double "$v"
  else
    v="${v//"'"/"\'"}"
    printf "'%s'" "$v"
  fi
}

# 双引号写法（仅 env_quote 在单引号无法无损表示时使用）：
# Compose 会对双引号值做转义展开与变量插值，所以 \、"、$ 必须转义。
env_quote_double() {
  local v="$1"
  v="${v//"\\"/$'\\\\'}"   # \ -> \\
  v="${v//'"'/$'\\"'}"     # " -> \"
  v="${v//'$'/$'\\$'}"     # $ -> \$
  printf '"%s"' "$v"
}

write_env_line() {
  printf '%s=%s\n' "$1" "$(env_quote "$2")" >> .env
}

# 与 apps/api/internal/config/config.go 保持一致的密钥校验（Validate() 的门禁）：
# IMGPROXY_KEY/SALT 必须为偶数长度十六进制、解码后至少 16 字节，且不能是
# 曾经公开在 .env.example 里的示例值；JWT/LOCAL_SIGN 至少 32 字符，不能以
# dev_ 或 replace_with_ 开头，且两者不能相同。
LEAKED_IMGPROXY_KEY="7365637265746b657931323334353637383930616263646566"
LEAKED_IMGPROXY_SALT="73656372657473616c7431323334353637383930616263646566"

is_valid_imgproxy_secret() {
  local value="$1" leaked="$2"
  [ -n "$value" ] || return 1
  [[ "$value" =~ ^[0-9a-fA-F]+$ ]] || return 1
  [ $(( ${#value} % 2 )) -eq 0 ] || return 1
  [ "${#value}" -ge 32 ] || return 1
  [ "${value,,}" != "${leaked,,}" ] || return 1
  return 0
}

is_valid_sign_secret() {
  local value="$1"
  [ "${#value}" -ge 32 ] || return 1
  case "$value" in
    dev_*|replace_with_*) return 1 ;;
  esac
  return 0
}

# DATA_ENCRYPTION_KEY：32 字节，64 位十六进制或 base64（标准/URL 字符集，可省略
# 填充），与 apps/api/internal/secretbox.ParseKey 一致。
is_valid_data_encryption_key() {
  local value="$1"
  [[ "$value" =~ ^[0-9a-fA-F]{64}$ ]] && return 0
  [[ "$value" =~ ^[A-Za-z0-9+/]{43}=?$ ]] && return 0
  [[ "$value" =~ ^[A-Za-z0-9_-]{43}=?$ ]] && return 0
  return 1
}

# 已存在但格式无效的 DATA_ENCRYPTION_KEY 绝不自动替换：换掉它会让数据库里
# 已加密的第三方凭据永久无法解密。缺失时才生成新值。
data_key_invalid_msg="已保存的 DATA_ENCRYPTION_KEY 格式无效（需 32 字节：64 位十六进制或 base64）。为避免数据库中已加密的第三方凭据无法恢复，脚本不会自动替换它；请修正 .env（或从备份 lumina_env_* 恢复原值）后重试。"

# 替换 .env 里某一键的值（不存在则追加），其它行原样保留。
set_env_line() {
  local key="$1" value="$2"
  local tmp found=0 line
  tmp="$(mktemp)"
  if [ -f .env ]; then
    while IFS= read -r line || [ -n "$line" ]; do
      case "$line" in
        "${key}="*|"export ${key}="*)
          printf '%s=%s\n' "$key" "$(env_quote "$value")" >> "$tmp"
          found=1
          ;;
        *) printf '%s\n' "$line" >> "$tmp" ;;
      esac
    done < .env
  fi
  if [ "$found" -eq 0 ]; then
    printf '%s=%s\n' "$key" "$(env_quote "$value")" >> "$tmp"
  fi
  mv "$tmp" .env
  chmod 600 .env
}

# 修复 .env 里会导致 API Validate() 拒绝启动的密钥：缺失、非十六进制/过短、
# 等于已公开示例值的 IMGPROXY_KEY/SALT，以及过短或仍为示例值的
# JWT_SECRET/LOCAL_SIGN_SECRET。坏值就地替换为新随机值；升级流程里本函数
# 在备份之后、启动之前执行，旧值保留在升级前备份里。注意：JWT_SECRET 被
# 重生成后，已登录会话与 API Token 会失效，需要重新登录。
repair_env_secrets() {
  local key salt jwt local_sign changed="false"
  key=$(read_existing_env IMGPROXY_KEY)
  salt=$(read_existing_env IMGPROXY_SALT)
  jwt=$(read_existing_env JWT_SECRET)
  local_sign=$(read_existing_env LOCAL_SIGN_SECRET)
  if ! is_valid_imgproxy_secret "$key" "$LEAKED_IMGPROXY_KEY"; then
    [ -n "$key" ] && warn "IMGPROXY_KEY 无效（非十六进制/过短/公开示例值），已自动重新生成。"
    key=$(gen_hex 32)
    changed="true"
  fi
  if ! is_valid_imgproxy_secret "$salt" "$LEAKED_IMGPROXY_SALT"; then
    [ -n "$salt" ] && warn "IMGPROXY_SALT 无效（非十六进制/过短/公开示例值），已自动重新生成。"
    salt=$(gen_hex 32)
    changed="true"
  fi
  if [ "${key,,}" = "${salt,,}" ]; then
    warn "IMGPROXY_KEY 与 IMGPROXY_SALT 相同，已重新生成 IMGPROXY_SALT。"
    salt=$(gen_hex 32)
    changed="true"
  fi
  if ! is_valid_sign_secret "$jwt"; then
    [ -n "$jwt" ] && warn "JWT_SECRET 无效（过短或仍为示例值），已自动重新生成；已登录会话与 API Token 将失效，需重新登录。"
    jwt=$(gen_hex 32)
    changed="true"
  fi
  if ! is_valid_sign_secret "$local_sign"; then
    [ -n "$local_sign" ] && warn "LOCAL_SIGN_SECRET 无效（过短或仍为示例值），已自动重新生成；旧的签名链接将失效。"
    local_sign=$(gen_hex 32)
    changed="true"
  fi
  if [ "$jwt" = "$local_sign" ]; then
    warn "JWT_SECRET 与 LOCAL_SIGN_SECRET 相同，已重新生成 LOCAL_SIGN_SECRET。"
    local_sign=$(gen_hex 32)
    changed="true"
  fi
  if [ "$changed" = "true" ]; then
    set_env_line IMGPROXY_KEY "$key"
    set_env_line IMGPROXY_SALT "$salt"
    set_env_line JWT_SECRET "$jwt"
    set_env_line LOCAL_SIGN_SECRET "$local_sign"
    ok "已修复 .env 中的无效密钥（旧值保留在升级前备份里）。"
  fi
  local data_key
  data_key=$(read_existing_env DATA_ENCRYPTION_KEY)
  if [ -z "$data_key" ]; then
    set_env_line DATA_ENCRYPTION_KEY "$(gen_hex 32)"
    ok "已生成 DATA_ENCRYPTION_KEY（用于加密后台保存的第三方凭据，请另行备份）。"
  elif ! is_valid_data_encryption_key "$data_key"; then
    err "$data_key_invalid_msg"
    return 1
  fi
  return 0
}

# .env 里安装脚本认识的键（重写 .env 时会重新写入的键）
KNOWN_ENV_KEYS="APP_DOMAIN CDN_DOMAIN HTTP_PORT HTTPS_PORT APP_PUBLIC_URL CDN_PUBLIC_URL ADMIN_USERNAME ADMIN_EMAIL ADMIN_PASSWORD JWT_SECRET LOCAL_SIGN_SECRET DATA_ENCRYPTION_KEY DATA_ENCRYPTION_KEYS_OLD POSTGRES_DB POSTGRES_USER POSTGRES_PASSWORD POSTGRES_PASSWORD_ENCODED POSTGRES_DB_ENCODED POSTGRES_USER_ENCODED REDIS_PASSWORD LOCAL_STORAGE_PATH LOCAL_ENABLED R2_ENABLED R2_ACCOUNT_ID R2_ENDPOINT R2_BUCKET R2_ACCESS_KEY_ID R2_SECRET_ACCESS_KEY R2_PUBLIC_URL SMART_ROUTE_THRESHOLD_MB IMGPROXY_KEY IMGPROXY_SALT CF_ZONE_ID CF_API_TOKEN MODERATION_WEBHOOK_URL MODERATION_WEBHOOK_SECRET UPLOAD_WEBHOOK_URL UPLOAD_WEBHOOK_SECRET GITHUB_CLIENT_ID GITHUB_CLIENT_SECRET GOOGLE_CLIENT_ID GOOGLE_CLIENT_SECRET AI_API_BASE AI_API_KEY AI_MODEL SMTP_HOST SMTP_PORT SMTP_USER SMTP_PASS SMTP_FROM"

# 把 .env 里不在已知键列表中的行（用户手动加的配置，如 BACKUP_RCLONE_REMOTE）
# 原样抽出来，重写 .env 后再追加回去，避免重装丢配置。
preserve_unknown_env_keys() {
  local out_file="$1"
  : > "$out_file"
  [ -f .env ] || return 0
  local line key
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      ''|'#'*) continue ;;
    esac
    key="${line%%=*}"
    # 去掉行首空白和可选的 `export ` 前缀：带 export 的已知键也必须被认出来，
    # 否则重写时会同时出现新值（文件头）和旧值（文件尾追加的原行），而 Compose
    # 以后出现的定义为准，脚本侧却读第一个值，两边分叉。
    key="${key#"${key%%[![:space:]]*}"}"
    key="${key#export }"
    key="${key#export$'\t'}"
    key="${key%"${key##*[![:space:]]}"}"
    case " $KNOWN_ENV_KEYS " in
      *" $key "*) ;;
      *) printf '%s\n' "$line" >> "$out_file" ;;
    esac
  done < .env
}

detect_public_ip() {
  local ip=""
  for url in "https://api.ipify.org" "https://ifconfig.me" "https://icanhazip.com"; do
    ip=$(curl -fsS --max-time 3 "$url" 2>/dev/null | tr -d '[:space:]' || true)
    if [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      echo "$ip"
      return 0
    fi
  done
  hostname -I 2>/dev/null | awk '{print $1}' || echo "127.0.0.1"
}

install_base_pkg() {
  local pkg="$1"
  if command -v apt-get >/dev/null 2>&1; then
    $SUDO apt-get update -qq && $SUDO apt-get install -y -qq "$pkg"
  elif command -v dnf >/dev/null 2>&1; then
    $SUDO dnf install -y -q "$pkg"
  elif command -v yum >/dev/null 2>&1; then
    $SUDO yum install -y -q "$pkg"
  elif command -v apk >/dev/null 2>&1; then
    $SUDO apk add --no-cache "$pkg"
  else
    err "无法自动安装 ${pkg}，请手动安装后重试。"
    exit 1
  fi
}

ensure_dependencies() {
  info "[1/6] 检查系统环境与依赖 ($(uname -s)/$(uname -m))..."
  for cmd in curl git; do
    if ! command -v "$cmd" >/dev/null 2>&1; then
      warn "未检测到 ${cmd}，正在自动安装..."
      install_base_pkg "$cmd"
    fi
  done

  if ! command -v docker >/dev/null 2>&1; then
    local install_docker="y"
    tty_read "未检测到 Docker，是否自动安装？[Y/n]: " install_docker "y"
    if [[ "${install_docker,,}" == "y" || "${install_docker,,}" == "yes" ]]; then
      curl -fsSL https://get.docker.com | $SUDO sh
      $SUDO systemctl enable --now docker 2>/dev/null || true
    else
      err "需要 Docker 环境，安装中止。"
      exit 1
    fi
  fi

  if ! $SUDO docker compose version >/dev/null 2>&1; then
    err "需要 Docker Compose v2 插件（docker compose），请升级 Docker 后重试。"
    exit 1
  fi
  ok "依赖就绪 ($($SUDO docker --version | cut -d',' -f1))"
}

# 构建前检查内存：Lumina 要同时构建 Go API 和 Next.js 前端，
# 2GB 机器上很容易卡死或被 OOM 杀掉（Next.js 构建单步就可能跑几分钟）。
# 只警告不拦截，由用户自己决定是否继续。
check_memory() {
  local mem_mb="0"
  if [ -r /proc/meminfo ]; then
    mem_mb=$(awk '/^MemTotal:/ {print int($2/1024)}' /proc/meminfo 2>/dev/null || echo "0")
  fi
  if [ "$mem_mb" -gt 0 ] && [ "$mem_mb" -lt 4096 ]; then
    warn "当前内存只有 ${mem_mb}MB，小于建议的 4GB：首次构建会很慢（可能 10 分钟以上），还可能被系统 OOM 杀掉。建议在 4GB 以上机器上安装（如 24GB 的大阪 VPS），2GB 机器只适合跑 s-ui 代理节点。"
  fi
}

# Locate or clone project directory
resolve_project_dir() {
  local script_dir=""
  if [ -n "${BASH_SOURCE[0]:-}" ] && [ -f "${BASH_SOURCE[0]}" ]; then
    script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  fi
  if [ -f "deploy/docker-compose.yml" ] && [ -f ".env.example" ]; then
    PROJECT_DIR="$(pwd)"
    ok "使用当前目录源码: ${PROJECT_DIR}"
    return 0
  elif [ -n "$script_dir" ] && [ -f "${script_dir}/deploy/docker-compose.yml" ] && [ -f "${script_dir}/.env.example" ]; then
    cd "$script_dir"
    PROJECT_DIR="$script_dir"
    ok "使用脚本所在目录源码: ${PROJECT_DIR}"
    return 0
  fi

  local target_dir=""
  tty_read "安装目录 [默认 ${DEFAULT_INSTALL_DIR}]: " target_dir "$DEFAULT_INSTALL_DIR"
  PROJECT_DIR="$target_dir"

  info "[2/6] 拉取 Lumina 源码至 ${PROJECT_DIR}..."
  if [ -d "${PROJECT_DIR}/.git" ]; then
    cd "$PROJECT_DIR"
    git fetch --all --prune
    git checkout "$REPO_BRANCH" 2>/dev/null || true
    git pull --ff-only origin "$REPO_BRANCH" || warn "当前目录存在本地修改，跳过自动拉取。"
  elif [ -f "${PROJECT_DIR}/deploy/docker-compose.yml" ]; then
    cd "$PROJECT_DIR"
  else
    $SUDO mkdir -p "$(dirname "$PROJECT_DIR")"
    $SUDO git clone --depth 1 -b "$REPO_BRANCH" "$REPO_URL" "$PROJECT_DIR"
    if [ "$(id -u)" -ne 0 ]; then
      $SUDO chown -R "$(id -u):$(id -g)" "$PROJECT_DIR"
    fi
    cd "$PROJECT_DIR"
  fi
  ok "项目目录: ${PROJECT_DIR}"
}

compose_cmd() {
  local mode="2"
  local app_domain
  app_domain=$(read_existing_env APP_DOMAIN)
  if [ -n "$app_domain" ] && [ "$app_domain" != ":80" ]; then
    mode="1"
  fi
  if [ "$mode" = "1" ]; then
    $SUDO docker compose --env-file .env -f deploy/docker-compose.yml "$@"
  else
    $SUDO docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.local.yml "$@"
  fi
}

check_port_in_use() {
  local port="$1"
  if command -v ss >/dev/null 2>&1; then
    ss -tulpn 2>/dev/null | grep -qE "[:.]${port}[[:space:]]" && return 0 || return 1
  elif command -v lsof >/dev/null 2>&1; then
    lsof -i ":${port}" >/dev/null 2>&1 && return 0 || return 1
  fi
  return 1
}

cmd_install() {
  echo -e "${BOLD}Lumina 一键安装程序${NC}"
  echo "----------------------------------------"

  ensure_dependencies
  resolve_project_dir

  # [3/6] Deployment Mode & Port
  echo ""
  info "[3/6] 选择部署模式与端口"
  echo "  1) 域名模式 (HTTPS / Caddy 自动签发证书，默认 80 & 443 端口)"
  echo "  2) IP / 专属端口模式 (明文 HTTP，默认专属端口 8380，不占用 80，也适合 1Panel/宝塔/Nginx 反代)"
  # 部署模式默认值取现有配置：已有域名模式部署时默认仍为域名模式，
  # 否则重装一路回车会把 APP_DOMAIN 重置为 :80、丢掉域名/HTTPS 配置。
  local existing_mode="2"
  local existing_domain_now
  existing_domain_now=$(read_existing_env APP_DOMAIN)
  if [ -n "$existing_domain_now" ] && [ "$existing_domain_now" != ":80" ]; then
    existing_mode="1"
  fi
  local deploy_mode=""
  tty_read "选择模式 [1/2, 默认 ${existing_mode}]: " deploy_mode "$existing_mode"

  local APP_DOMAIN=":80"
  local CDN_DOMAIN=":8088"
  local HTTP_PORT
  HTTP_PORT=$(read_existing_env HTTP_PORT); HTTP_PORT="${HTTP_PORT:-8380}"
  local HTTPS_PORT
  HTTPS_PORT=$(read_existing_env HTTPS_PORT); HTTPS_PORT="${HTTPS_PORT:-443}"
  local APP_PUBLIC_URL="http://localhost"
  local CDN_PUBLIC_URL="http://localhost"

  if [ "$deploy_mode" = "1" ]; then
    local existing_domain
    existing_domain=$(read_existing_env APP_DOMAIN)
    [ "$existing_domain" = ":80" ] && existing_domain=""
    APP_DOMAIN=""
    while [ -z "$APP_DOMAIN" ]; do
      tty_read "主站域名 (如 img.example.com${existing_domain:+, 默认 $existing_domain}): " APP_DOMAIN "$existing_domain"
    done
    local cdn_input=""
    tty_read "独立 CDN 域名 (可回车留空与主站共用): " cdn_input ""
    local DOM_HTTP_PORT="80"
    tty_read "HTTP 端口 (Caddy 自动证书需 80) [默认 ${DOM_HTTP_PORT}]: " DOM_HTTP_PORT "$DOM_HTTP_PORT"
    HTTP_PORT="$DOM_HTTP_PORT"
    tty_read "HTTPS 端口 [默认 ${HTTPS_PORT}]: " HTTPS_PORT "$HTTPS_PORT"
    if [ "$HTTPS_PORT" = "443" ]; then
      APP_PUBLIC_URL="https://${APP_DOMAIN}"
    else
      APP_PUBLIC_URL="https://${APP_DOMAIN}:${HTTPS_PORT}"
    fi
    if [ -z "$cdn_input" ] || [ "$cdn_input" = "$APP_DOMAIN" ]; then
      CDN_DOMAIN=":8088"
      CDN_PUBLIC_URL="${APP_PUBLIC_URL}"
    else
      CDN_DOMAIN="$cdn_input"
      if [ "$HTTPS_PORT" = "443" ]; then
        CDN_PUBLIC_URL="https://${CDN_DOMAIN}"
      else
        CDN_PUBLIC_URL="https://${CDN_DOMAIN}:${HTTPS_PORT}"
      fi
    fi
    if check_port_in_use "$HTTP_PORT" || check_port_in_use "$HTTPS_PORT"; then
      warn "检测到 ${HTTP_PORT} 或 ${HTTPS_PORT} 端口已被占用（如已有 Nginx/Apache 或旧版 Lumina），若启动失败请更换端口或先释放占用。"
    fi
    info "域名模式：Caddy 将自动签发证书，全站强制 HTTPS。"
  else
    local detected_ip
    detected_ip=$(detect_public_ip)
    local server_ip=""
    tty_read "服务器公网 IP 或域名 [默认 ${detected_ip}]: " server_ip "$detected_ip"
    while true; do
      tty_read "Lumina 专属访问端口 (1-65535，默认专属端口 8380) [默认 ${HTTP_PORT}]: " HTTP_PORT "$HTTP_PORT"
      if [[ "$HTTP_PORT" =~ ^[0-9]+$ ]] && [ "$HTTP_PORT" -ge 1 ] && [ "$HTTP_PORT" -le 65535 ]; then
        if check_port_in_use "$HTTP_PORT"; then
          warn "检测到端口 ${HTTP_PORT} 已被占用！"
          local force_port="n"
          tty_read "是否仍强制使用端口 ${HTTP_PORT}？(选 N 可重新输入其他端口) [y/N]: " force_port "n"
          if [[ "${force_port,,}" == "y" || "${force_port,,}" == "yes" ]]; then
            break
          fi
        else
          break
        fi
      else
        warn "请输入有效的端口号 (1-65535)"
        HTTP_PORT="8080"
      fi
    done
    if [ "$HTTP_PORT" = "80" ]; then
      APP_PUBLIC_URL="http://${server_ip}"
    else
      APP_PUBLIC_URL="http://${server_ip}:${HTTP_PORT}"
    fi
    CDN_PUBLIC_URL="${APP_PUBLIC_URL}"
    err "警告：IP 模式使用明文 HTTP——登录密码、会话 Cookie 与 API Token 在传输中不加密，同一网络下可被窃听或劫持。"
    err "如有域名请改用域名模式（HTTPS，Caddy 自动签发证书），或在前方自备 HTTPS 反代；继续即表示你接受该风险。"
    local accept_http="y"
    tty_read "确认继续使用明文 HTTP 安装？[Y/n]: " accept_http "y"
    if [[ "${accept_http,,}" != "y" && "${accept_http,,}" != "yes" ]]; then
      info "已取消安装。如需 HTTPS，请重新运行并选择域名模式。"
      exit 0
    fi
  fi

  # [4/6] Admin & Storage
  echo ""
  info "[4/6] 配置管理员账号与存储引擎"
  local DEFAULT_USER DEFAULT_EMAIL DEFAULT_PASS
  DEFAULT_USER=$(read_existing_env ADMIN_USERNAME); DEFAULT_USER="${DEFAULT_USER:-admin}"
  DEFAULT_EMAIL=$(read_existing_env ADMIN_EMAIL); DEFAULT_EMAIL="${DEFAULT_EMAIL:-admin@example.com}"
  DEFAULT_PASS=$(read_existing_env ADMIN_PASSWORD); DEFAULT_PASS="${DEFAULT_PASS:-Lumina_$(gen_hex 6)!}"

  local ADMIN_USERNAME ADMIN_EMAIL ADMIN_PASSWORD
  tty_read "管理员用户名 [默认 ${DEFAULT_USER}]: " ADMIN_USERNAME "$DEFAULT_USER"
  tty_read "管理员邮箱 [默认 ${DEFAULT_EMAIL}]: " ADMIN_EMAIL "$DEFAULT_EMAIL"
  tty_read "管理员密码 [回车沿用/自动生成]: " ADMIN_PASSWORD "$DEFAULT_PASS" secret

  local R2_ENABLED R2_ACCOUNT_ID R2_ENDPOINT R2_BUCKET R2_ACCESS_KEY_ID R2_SECRET_ACCESS_KEY R2_PUBLIC_URL
  R2_ENABLED=$(read_existing_env R2_ENABLED); R2_ENABLED="${R2_ENABLED:-false}"
  R2_ACCOUNT_ID=$(read_existing_env R2_ACCOUNT_ID)
  R2_ENDPOINT=$(read_existing_env R2_ENDPOINT)
  R2_BUCKET=$(read_existing_env R2_BUCKET)
  R2_ACCESS_KEY_ID=$(read_existing_env R2_ACCESS_KEY_ID)
  R2_SECRET_ACCESS_KEY=$(read_existing_env R2_SECRET_ACCESS_KEY)
  R2_PUBLIC_URL=$(read_existing_env R2_PUBLIC_URL)

  local enable_r2="n"
  tty_read "是否配置 Cloudflare R2 / S3 外部对象存储？[y/N]: " enable_r2 "n"
  if [[ "${enable_r2,,}" == "y" || "${enable_r2,,}" == "yes" ]]; then
    R2_ENABLED="true"
    tty_read "Endpoint URL [${R2_ENDPOINT}]: " R2_ENDPOINT "$R2_ENDPOINT"
    tty_read "Bucket 名称 [${R2_BUCKET}]: " R2_BUCKET "$R2_BUCKET"
    tty_read "Access Key ID [${R2_ACCESS_KEY_ID}]: " R2_ACCESS_KEY_ID "$R2_ACCESS_KEY_ID"
    tty_read "Secret Access Key [回车保留旧值]: " R2_SECRET_ACCESS_KEY "$R2_SECRET_ACCESS_KEY" secret
    tty_read "公开访问域名 (可选) [${R2_PUBLIC_URL}]: " R2_PUBLIC_URL "$R2_PUBLIC_URL"
  else
    # 明确选“不配置”时必须把旧值关掉，否则重装后 R2 仍启用，
    # API 会拿着旧的（可能已失效的）R2 凭证走 R2 路径，提示与实际不符。
    R2_ENABLED="false"
  fi

  # [5/6] Write .env (preserving ALL existing secrets & optional integrations)
  echo ""
  info "[5/6] 生成安全配置文件 .env..."
  if [ -f ".env" ]; then
    local backup_name=".env.bak.$(date +%Y%m%d_%H%M%S)"
    cp .env "$backup_name"
    warn "已备份原配置至 ${backup_name}"
  fi

  local JWT_SECRET LOCAL_SIGN_SECRET PG_PASS REDIS_PASS IMG_KEY IMG_SALT DATA_KEY DATA_KEYS_OLD
  # 已保存的密钥若无效（过短、仍为示例值、非十六进制等），API 的 Validate()
  # 会拒绝启动；缺失时静默生成，无效的旧值则警告后重新生成。
  JWT_SECRET=$(read_existing_env JWT_SECRET)
  if ! is_valid_sign_secret "$JWT_SECRET"; then
    [ -n "$JWT_SECRET" ] && warn "已保存的 JWT_SECRET 无效（过短或仍为示例值），已自动重新生成；旧会话与 API Token 将失效。"
    JWT_SECRET=$(gen_hex 32)
  fi
  LOCAL_SIGN_SECRET=$(read_existing_env LOCAL_SIGN_SECRET)
  if ! is_valid_sign_secret "$LOCAL_SIGN_SECRET"; then
    [ -n "$LOCAL_SIGN_SECRET" ] && warn "已保存的 LOCAL_SIGN_SECRET 无效（过短或仍为示例值），已自动重新生成；旧的签名链接将失效。"
    LOCAL_SIGN_SECRET=$(gen_hex 32)
  fi
  if [ "$JWT_SECRET" = "$LOCAL_SIGN_SECRET" ]; then
    warn "JWT_SECRET 与 LOCAL_SIGN_SECRET 相同，已重新生成 LOCAL_SIGN_SECRET。"
    LOCAL_SIGN_SECRET=$(gen_hex 32)
  fi
  DATA_KEY=$(read_existing_env DATA_ENCRYPTION_KEY)
  if [ -z "$DATA_KEY" ]; then
    DATA_KEY=$(gen_hex 32)
  elif ! is_valid_data_encryption_key "$DATA_KEY"; then
    err "$data_key_invalid_msg"
    exit 1
  fi
  DATA_KEYS_OLD=$(read_existing_env DATA_ENCRYPTION_KEYS_OLD)
  PG_PASS=$(read_existing_env POSTGRES_PASSWORD); PG_PASS="${PG_PASS:-$(gen_hex 16)}"
  REDIS_PASS=$(read_existing_env REDIS_PASSWORD); REDIS_PASS="${REDIS_PASS:-$(gen_hex 16)}"
  IMG_KEY=$(read_existing_env IMGPROXY_KEY)
  if ! is_valid_imgproxy_secret "$IMG_KEY" "$LEAKED_IMGPROXY_KEY"; then
    [ -n "$IMG_KEY" ] && warn "已保存的 IMGPROXY_KEY 无效（非十六进制/过短/公开示例值），已自动重新生成。"
    IMG_KEY=$(gen_hex 32)
  fi
  IMG_SALT=$(read_existing_env IMGPROXY_SALT)
  if ! is_valid_imgproxy_secret "$IMG_SALT" "$LEAKED_IMGPROXY_SALT"; then
    [ -n "$IMG_SALT" ] && warn "已保存的 IMGPROXY_SALT 无效（非十六进制/过短/公开示例值），已自动重新生成。"
    IMG_SALT=$(gen_hex 32)
  fi
  if [ "${IMG_KEY,,}" = "${IMG_SALT,,}" ]; then
    warn "IMGPROXY_KEY 与 IMGPROXY_SALT 相同，已重新生成 IMGPROXY_SALT。"
    IMG_SALT=$(gen_hex 32)
  fi

  local SMART_ROUTE_THRESHOLD_MB AI_API_BASE AI_API_KEY AI_MODEL SMTP_HOST SMTP_PORT SMTP_USER SMTP_PASS SMTP_FROM
  local CF_ZONE_ID CF_API_TOKEN MODERATION_WEBHOOK_URL MODERATION_WEBHOOK_SECRET UPLOAD_WEBHOOK_URL UPLOAD_WEBHOOK_SECRET
  local GITHUB_CLIENT_ID GITHUB_CLIENT_SECRET GOOGLE_CLIENT_ID GOOGLE_CLIENT_SECRET

  SMART_ROUTE_THRESHOLD_MB=$(read_existing_env SMART_ROUTE_THRESHOLD_MB); SMART_ROUTE_THRESHOLD_MB="${SMART_ROUTE_THRESHOLD_MB:-5}"
  AI_API_BASE=$(read_existing_env AI_API_BASE); AI_API_BASE="${AI_API_BASE:-https://api.openai.com/v1}"
  AI_API_KEY=$(read_existing_env AI_API_KEY)
  AI_MODEL=$(read_existing_env AI_MODEL); AI_MODEL="${AI_MODEL:-gpt-4o-mini}"
  SMTP_HOST=$(read_existing_env SMTP_HOST)
  SMTP_PORT=$(read_existing_env SMTP_PORT); SMTP_PORT="${SMTP_PORT:-587}"
  SMTP_USER=$(read_existing_env SMTP_USER)
  SMTP_PASS=$(read_existing_env SMTP_PASS)
  SMTP_FROM=$(read_existing_env SMTP_FROM)
  CF_ZONE_ID=$(read_existing_env CF_ZONE_ID)
  CF_API_TOKEN=$(read_existing_env CF_API_TOKEN)
  MODERATION_WEBHOOK_URL=$(read_existing_env MODERATION_WEBHOOK_URL)
  MODERATION_WEBHOOK_SECRET=$(read_existing_env MODERATION_WEBHOOK_SECRET)
  UPLOAD_WEBHOOK_URL=$(read_existing_env UPLOAD_WEBHOOK_URL)
  UPLOAD_WEBHOOK_SECRET=$(read_existing_env UPLOAD_WEBHOOK_SECRET)
  GITHUB_CLIENT_ID=$(read_existing_env GITHUB_CLIENT_ID)
  GITHUB_CLIENT_SECRET=$(read_existing_env GITHUB_CLIENT_SECRET)
  GOOGLE_CLIENT_ID=$(read_existing_env GOOGLE_CLIENT_ID)
  GOOGLE_CLIENT_SECRET=$(read_existing_env GOOGLE_CLIENT_SECRET)

  local PG_DB PG_USER PG_PASS_ENCODED PG_DB_ENCODED PG_USER_ENCODED preserved_file
  PG_DB=$(read_existing_env POSTGRES_DB); PG_DB="${PG_DB:-lumina}"
  PG_USER=$(read_existing_env POSTGRES_USER); PG_USER="${PG_USER:-lumina}"
  PG_PASS_ENCODED=$(urlencode "$PG_PASS")
  # 库名/用户名也可能含 URL 特殊字符（@ : / ? # 等），同样编码后拼 DATABASE_URL。
  PG_DB_ENCODED=$(urlencode "$PG_DB")
  PG_USER_ENCODED=$(urlencode "$PG_USER")

  preserved_file="$(mktemp)"
  preserve_unknown_env_keys "$preserved_file"

  # 用 write_env_line 逐行写 .env：值以单引号包裹，$、反引号、$()、#、空格等
  # 都不会被展开或截断（旧的未加引号 <<EOF 会把这类密码写坏）。
  : > .env
  write_env_line APP_DOMAIN "$APP_DOMAIN"
  write_env_line CDN_DOMAIN "$CDN_DOMAIN"
  write_env_line HTTP_PORT "$HTTP_PORT"
  write_env_line HTTPS_PORT "$HTTPS_PORT"
  write_env_line APP_PUBLIC_URL "$APP_PUBLIC_URL"
  write_env_line CDN_PUBLIC_URL "$CDN_PUBLIC_URL"
  printf '\n' >> .env
  write_env_line ADMIN_USERNAME "$ADMIN_USERNAME"
  write_env_line ADMIN_EMAIL "$ADMIN_EMAIL"
  write_env_line ADMIN_PASSWORD "$ADMIN_PASSWORD"
  printf '\n' >> .env
  write_env_line JWT_SECRET "$JWT_SECRET"
  write_env_line LOCAL_SIGN_SECRET "$LOCAL_SIGN_SECRET"
  write_env_line DATA_ENCRYPTION_KEY "$DATA_KEY"
  write_env_line DATA_ENCRYPTION_KEYS_OLD "$DATA_KEYS_OLD"
  printf '\n' >> .env
  write_env_line POSTGRES_DB "$PG_DB"
  write_env_line POSTGRES_USER "$PG_USER"
  write_env_line POSTGRES_PASSWORD "$PG_PASS"
  write_env_line POSTGRES_PASSWORD_ENCODED "$PG_PASS_ENCODED"
  write_env_line POSTGRES_DB_ENCODED "$PG_DB_ENCODED"
  write_env_line POSTGRES_USER_ENCODED "$PG_USER_ENCODED"
  write_env_line REDIS_PASSWORD "$REDIS_PASS"
  printf '\n' >> .env
  write_env_line LOCAL_STORAGE_PATH "/data/uploads"
  write_env_line LOCAL_ENABLED "true"
  printf '\n' >> .env
  write_env_line R2_ENABLED "$R2_ENABLED"
  write_env_line R2_ACCOUNT_ID "$R2_ACCOUNT_ID"
  write_env_line R2_ENDPOINT "$R2_ENDPOINT"
  write_env_line R2_BUCKET "$R2_BUCKET"
  write_env_line R2_ACCESS_KEY_ID "$R2_ACCESS_KEY_ID"
  write_env_line R2_SECRET_ACCESS_KEY "$R2_SECRET_ACCESS_KEY"
  write_env_line R2_PUBLIC_URL "$R2_PUBLIC_URL"
  printf '\n' >> .env
  write_env_line SMART_ROUTE_THRESHOLD_MB "$SMART_ROUTE_THRESHOLD_MB"
  printf '\n' >> .env
  write_env_line IMGPROXY_KEY "$IMG_KEY"
  write_env_line IMGPROXY_SALT "$IMG_SALT"
  printf '\n' >> .env
  write_env_line CF_ZONE_ID "$CF_ZONE_ID"
  write_env_line CF_API_TOKEN "$CF_API_TOKEN"
  write_env_line MODERATION_WEBHOOK_URL "$MODERATION_WEBHOOK_URL"
  write_env_line MODERATION_WEBHOOK_SECRET "$MODERATION_WEBHOOK_SECRET"
  write_env_line UPLOAD_WEBHOOK_URL "$UPLOAD_WEBHOOK_URL"
  write_env_line UPLOAD_WEBHOOK_SECRET "$UPLOAD_WEBHOOK_SECRET"
  write_env_line GITHUB_CLIENT_ID "$GITHUB_CLIENT_ID"
  write_env_line GITHUB_CLIENT_SECRET "$GITHUB_CLIENT_SECRET"
  write_env_line GOOGLE_CLIENT_ID "$GOOGLE_CLIENT_ID"
  write_env_line GOOGLE_CLIENT_SECRET "$GOOGLE_CLIENT_SECRET"
  printf '\n' >> .env
  write_env_line AI_API_BASE "$AI_API_BASE"
  write_env_line AI_API_KEY "$AI_API_KEY"
  write_env_line AI_MODEL "$AI_MODEL"
  printf '\n' >> .env
  write_env_line SMTP_HOST "$SMTP_HOST"
  write_env_line SMTP_PORT "$SMTP_PORT"
  write_env_line SMTP_USER "$SMTP_USER"
  write_env_line SMTP_PASS "$SMTP_PASS"
  write_env_line SMTP_FROM "$SMTP_FROM"
  # 追加重装前 .env 里未列入的键（原样保留，如 BACKUP_RCLONE_REMOTE）
  if [ -s "$preserved_file" ]; then
    printf '\n' >> .env
    cat "$preserved_file" >> .env
  fi
  rm -f "$preserved_file"

  chmod 600 .env
  mkdir -p data/uploads backups
  ok "已写入 .env（权限 600）并初始化数据目录"

  # [6/6] Build & Start
  echo ""
  check_memory
  info "[6/6] 构建镜像并启动容器（首次构建约需 1-3 分钟，低内存机器可能需要 10 分钟以上）..."
  # 串行构建：不要让 Go 和 Node 同时抢内存，2GB 机器上并行构建是卡死的直接原因。
  if [ "$deploy_mode" = "1" ]; then
    $SUDO docker compose --env-file .env -f deploy/docker-compose.yml build api
    $SUDO docker compose --env-file .env -f deploy/docker-compose.yml build web
    $SUDO docker compose --env-file .env -f deploy/docker-compose.yml up -d
  else
    $SUDO docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.local.yml build api
    $SUDO docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.local.yml build web
    $SUDO docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.local.yml up -d
  fi

  local healthy="false"
  # 等待上限 300 秒：api/web 健康检查 start_period 为 120 秒，2GB 冷启动
  # 常常超过旧的 80 秒上限；超过 start_period 后故障容器约 170 秒才判
  # unhealthy，300 秒覆盖"慢启动但最终就绪"，又不会无限等下去。
  for _ in $(seq 1 150); do
    # 探 /api/ready（会 ping Postgres+Redis），不要探恒返回 ok 的 /api/health，
    # 否则数据库挂了也会误报部署成功。
    if curl -fsS "http://127.0.0.1:${HTTP_PORT}/api/ready" >/dev/null 2>&1 || \
       $SUDO docker compose --env-file .env -f deploy/docker-compose.yml exec -T api wget -qO- "http://127.0.0.1:8080/api/ready" >/dev/null 2>&1; then
      healthy="true"
      break
    fi
    sleep 2
  done

  echo ""
  echo "========================================"
  if [ "$healthy" = "true" ]; then
    echo -e "${BOLD}${GREEN}Lumina 部署成功！${NC}"
  else
    err "健康检查失败：服务在 300 秒内未就绪（/api/ready 未返回成功），请执行 bash install.sh logs 查看日志。"
    exit 1
  fi
  echo "  项目目录: ${PROJECT_DIR}"
  echo "  访问地址: ${APP_PUBLIC_URL}"
  if [ "$deploy_mode" != "1" ]; then
    echo "  注意: 当前为 HTTP 明文访问，建议尽快改用域名模式（HTTPS）或在前方加 HTTPS 反代。"
  fi
  echo "  管理员:   ${ADMIN_USERNAME} (${ADMIN_EMAIL})"
  echo "  管理员密码: ${ADMIN_PASSWORD}"
  echo "  （请立即保存，只显示这一次；之后可在 .env 的 ADMIN_PASSWORD 查看）"
  echo "----------------------------------------"
  echo "  常用运维命令（在 ${PROJECT_DIR} 目录执行）:"
  echo "    升级更新: bash install.sh update"
  echo "    备份数据: bash install.sh backup"
  echo "    定时备份: bash install.sh cron-backup enable"
  echo "    查看日志: bash install.sh logs"
  echo "    查看状态: bash install.sh status"
  echo "    停止服务: bash install.sh stop"
  echo "========================================"
}

ensure_in_repo() {
  local script_dir=""
  if [ -n "${BASH_SOURCE[0]:-}" ] && [ -f "${BASH_SOURCE[0]}" ]; then
    script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  fi
  if [ ! -f "deploy/docker-compose.yml" ] && [ -n "$script_dir" ] && [ -f "${script_dir}/deploy/docker-compose.yml" ]; then
    cd "$script_dir"
  elif [ ! -f "deploy/docker-compose.yml" ] && [ -f "${DEFAULT_INSTALL_DIR}/deploy/docker-compose.yml" ]; then
    cd "$DEFAULT_INSTALL_DIR"
  fi
  if [ ! -f "deploy/docker-compose.yml" ] || [ ! -f ".env" ]; then
    err "未找到 Lumina 安装目录或 .env 配置，请先进入项目目录或执行 bash install.sh install"
    exit 1
  fi
}

cmd_update() {
  local skip_backup="false"
  while [ $# -gt 0 ]; do
    case "$1" in
      --skip-backup) skip_backup="true" ;;
      -h|--help)
        echo "用法: bash install.sh update [--skip-backup]"
        echo "  --skip-backup  跳过升级前备份（默认先备份；跳过后升级失败无法一键回滚数据）"
        return 0
        ;;
      *)
        err "未知参数: $1（可用参数: --skip-backup）"
        return 1
        ;;
    esac
    shift
  done
  ensure_in_repo
  if [ ! -d ".git" ]; then
    err "当前目录没有 .git，无法拉取最新代码（zip 安装请手动替换文件后再升级）。"
    exit 1
  fi
  if [ "$skip_backup" = "true" ]; then
    warn "已按 --skip-backup 跳过升级前备份：升级失败将无法一键回滚数据。"
  else
    info "升级前先备份（保留 .env 与所有数据卷）..."
    if ! cmd_backup --quiet; then
      err "升级前备份失败，已中止升级。"
      exit 1
    fi
  fi
  # 旧 .env 里的密钥若缺失/无效（公开示例值、非十六进制、过短等），API 的
  # Validate() 会拒绝启动导致升级后 crash-loop；先自动修复再启动新版。
  # （直接 docker compose up 升级不会做这一步，请改用 bash install.sh update。）
  repair_env_secrets
  info "正在拉取最新代码并平滑升级（保留 .env 与所有数据卷）..."
  if ! git pull --ff-only origin "$REPO_BRANCH"; then
    err "拉取最新代码失败（可能存在本地修改），已中止升级。"
    exit 1
  fi
  # 串行构建：不要让 Go 和 Node 同时抢内存，低内存机器上并行构建容易卡死。
  compose_cmd build api
  compose_cmd build web
  compose_cmd up -d
  ok "升级完成！"
}

cmd_backup() {
  ensure_in_repo
  local quiet="false"
  local retain_days="7"
  while [ $# -gt 0 ]; do
    case "$1" in
      --quiet|-q) quiet="true" ;;
      --retain) retain_days="${2:-7}"; shift ;;
    esac
    shift
  done

  mkdir -p backups
  local ts pg_user pg_db
  ts=$(date +%Y%m%d_%H%M%S)
  pg_user=$(read_existing_env POSTGRES_USER); pg_user="${pg_user:-lumina}"
  pg_db=$(read_existing_env POSTGRES_DB); pg_db="${pg_db:-lumina}"

  local db_file="backups/lumina_db_${ts}.sql"
  local uploads_file="backups/lumina_uploads_${ts}.tar.gz"
  local env_file="backups/lumina_env_${ts}"
  local redis_file="backups/lumina_redis_${ts}.tar.gz"
  local caddy_file="backups/lumina_caddy_${ts}.tar.gz"
  # 本次被跳过的步骤（栈未运行 / 目录不存在 / 远端同步失败等）；有跳过时
  # 最后只警告不失败，调用方（cmd_update）的“备份失败”分支只在真正失败时触发。
  # 注意：本函数用 return 而不用 exit 调用方才能收到失败（见低-106）。
  local skipped=""

  [ "$quiet" = "false" ] && info "备份 PostgreSQL 数据库..."
  if ! compose_cmd exec -T postgres pg_dump -U "$pg_user" "$pg_db" > "$db_file"; then
    # 栈处于停止状态时 pg_dump 必然失败：这不是数据损坏，只跳过数据库备份。
    if [ -z "$(compose_cmd ps -q postgres 2>/dev/null || true)" ]; then
      warn "PostgreSQL 容器未运行，跳过数据库备份（栈处于停止状态；升级启动后请检查数据是否正常）。"
      rm -f "$db_file"
      db_file=""
      skipped="${skipped} 数据库（容器未运行）"
    else
      err "数据库备份失败（pg_dump 出错），已中止备份。"
      rm -f "$db_file"
      return 1
    fi
  elif [ ! -s "$db_file" ]; then
    err "数据库备份文件为空，已中止备份。"
    rm -f "$db_file"
    return 1
  fi

  [ "$quiet" = "false" ] && info "打包本地上传文件..."
  if [ -d data/uploads ]; then
    if ! tar -czf "$uploads_file" -C data uploads; then
      err "上传文件打包失败，已中止备份。"
      rm -f "$uploads_file"
      return 1
    fi
  else
    warn "data/uploads 不存在，跳过上传文件备份（没有本地上传文件需要备份）。"
    uploads_file=""
    skipped="${skipped} 上传文件（目录不存在）"
  fi

  [ "$quiet" = "false" ] && info "备份配置文件与缓存数据..."
  if ! cp .env "$env_file"; then
    err "备份 .env 失败，已中止备份。"
    return 1
  fi
  chmod 600 "$env_file"
  if ! compose_cmd run --rm --no-deps --entrypoint tar redis -czf - -C /data . > "$redis_file"; then
    err "Redis 数据备份失败，已中止备份。"
    rm -f "$redis_file"
    return 1
  fi
  if ! compose_cmd run --rm --no-deps --entrypoint tar caddy -czf - -C /data . > "$caddy_file"; then
    err "Caddy 数据备份失败，已中止备份。"
    rm -f "$caddy_file"
    return 1
  fi

  if [ -n "$db_file" ] && [ -f "$db_file" ]; then chmod 600 "$db_file"; fi
  if [ -n "$uploads_file" ] && [ -f "$uploads_file" ]; then chmod 600 "$uploads_file"; fi
  if [ -n "$redis_file" ] && [ -f "$redis_file" ]; then chmod 600 "$redis_file"; fi
  if [ -n "$caddy_file" ] && [ -f "$caddy_file" ]; then chmod 600 "$caddy_file"; fi
  # 备份文件含数据库全量（库内 R2/AI/SMTP/TOTP 密钥均为明文）与 Caddy TLS 私钥，
  # 必须 600：默认 umask 下 shell 重定向/tar 会生成 0644，全机用户可读。
  if [[ "$retain_days" =~ ^[0-9]+$ ]] && [ "$retain_days" -gt 0 ]; then
    find backups -maxdepth 1 -type f \( -name "lumina_db_*.sql" -o -name "lumina_uploads_*.tar.gz" -o -name "lumina_env_*" -o -name "lumina_redis_*.tar.gz" -o -name "lumina_caddy_*.tar.gz" \) -mtime +"$retain_days" -delete 2>/dev/null || true
  fi

  local rclone_remote
  rclone_remote=$(read_existing_env BACKUP_RCLONE_REMOTE)
  if [ -n "$rclone_remote" ]; then
    if ! command -v rclone >/dev/null 2>&1; then
      # 本地备份已完成，远端同步失败不应让整次备份（及升级）失败。
      warn "已配置 BACKUP_RCLONE_REMOTE 但系统未安装 rclone，远端同步已跳过（本地备份已完成）。"
      skipped="${skipped} 远端同步（未安装 rclone）"
    else
      local f sync_failed="false"
      for f in "$db_file" "$uploads_file" "$env_file" "$redis_file" "$caddy_file"; do
        if [ -n "$f" ] && [ -f "$f" ]; then
          if ! rclone copy "$f" "$rclone_remote" >/dev/null 2>&1; then
            warn "同步备份 ${f} 到远端失败（本地备份已保留）。"
            sync_failed="true"
          fi
        fi
      done
      [ "$sync_failed" = "true" ] && skipped="${skipped} 远端同步（部分文件失败）"
    fi
  fi

  if [ -n "$skipped" ]; then
    warn "备份部分完成，已跳过:${skipped}；其余文件已写入 backups/。"
  else
    [ "$quiet" = "false" ] && ok "备份完成：${db_file}、${uploads_file}、${env_file}、${redis_file}、${caddy_file}（已清理 ${retain_days} 天前旧备份）"
  fi
  # 显式返回 0：上面最后一行在 --quiet 时条件为假，其退出码不能作为函数返回值，
  # 否则 cmd_update 会把成功的备份误判为失败。
  return 0
}

cmd_cron_backup() {
  ensure_in_repo
  local action="${1:-enable}"
  local marker="# lumina-auto-backup"
  if ! command -v crontab >/dev/null 2>&1; then
    err "系统未安装 crontab，请先安装 cron 后重试。"
    exit 1
  fi
  case "$action" in
    status)
      if crontab -l 2>/dev/null | grep -F "$marker" >/dev/null; then
        ok "定时自动备份已开启："
        crontab -l 2>/dev/null | grep -F "$marker"
      else
        warn "定时自动备份未开启。执行 bash install.sh cron-backup enable 可一键启用。"
      fi
      ;;
    disable|off|remove)
      (crontab -l 2>/dev/null | grep -vF "$marker") | crontab - 2>/dev/null || true
      ok "已关闭 Lumina 定时自动备份。"
      ;;
    enable|on|*)
      local backup_hour="3"
      local backup_min="30"
      local retain_days="7"
      tty_read "每日备份时间（小时 0-23）[默认 3]: " backup_hour "3"
      tty_read "每日备份时间（分钟 0-59）[默认 30]: " backup_min "30"
      tty_read "本地备份保留天数 [默认 7]: " retain_days "7"
      local repo_abs
      repo_abs="$(pwd)"
      local cron_line="${backup_min} ${backup_hour} * * * bash \"${repo_abs}/install.sh\" backup --quiet --retain ${retain_days} >> \"${repo_abs}/backups/cron.log\" 2>&1 ${marker}"
      (crontab -l 2>/dev/null | grep -vF "$marker"; echo "$cron_line") | crontab -
      ok "已开启每日 ${backup_hour}:$(printf '%02d' "$backup_min") 自动备份（保留 ${retain_days} 天）！"
      echo "  如需同步到 R2/S3，可在 .env 中添加 BACKUP_RCLONE_REMOTE=remote:bucket/path"
      ;;
  esac
}

cmd_uninstall() {
  ensure_in_repo
  local confirm="n"
  tty_read "确认停止并移除 Lumina 容器？（上传图片与数据库卷默认保留）[y/N]: " confirm "n"
  if [[ "${confirm,,}" != "y" ]]; then
    info "已取消卸载。"
    exit 0
  fi
  local purge="n"
  tty_read "是否同时彻底删除 PostgreSQL/Redis 数据卷（不可恢复）？[y/N]: " purge "n"
  if [[ "${purge,,}" == "y" ]]; then
    compose_cmd down -v
    warn "已移除容器及数据库卷（本地 data/uploads 仍保留，如需删除请手动清理）。"
  else
    compose_cmd down
    ok "已停止并移除容器，数据卷与上传目录已保留。"
  fi
}

show_help() {
  cat <<EOF
Lumina 一键安装与运维脚本

用法:
  远程一键安装:
    bash <(curl -fsSL https://raw.githubusercontent.com/vmenzo/Lumina/main/install.sh)

  本地命令:
    bash install.sh install     全新安装或交互式重新配置（默认）
    bash install.sh update [--skip-backup]  拉取最新代码并平滑重建升级（默认先备份；--skip-backup 跳过备份）
    bash install.sh backup      备份数据库与本地图片至 backups/
    bash install.sh cron-backup 开启/查看/关闭每日定时自动备份 (enable|status|disable)
    bash install.sh status      查看所有容器运行状态
    bash install.sh logs        实时查看服务日志
    bash install.sh restart     重启全部服务
    bash install.sh stop        停止全部服务
    bash install.sh uninstall   卸载容器（可选保留数据）

环境变量（可选）:
  LUMINA_DIR=/opt/lumina        指定安装目录
  LUMINA_REPO=<git-url>         指定自定义仓库地址
  LUMINA_BRANCH=main            指定拉取分支
EOF
}

ACTION="${1:-install}"
case "$ACTION" in
  install)   cmd_install ;;
  update)    shift; cmd_update "$@" ;;
  backup)      shift; cmd_backup "$@" ;;
  cron-backup) shift; cmd_cron_backup "$@" ;;
  status)    ensure_in_repo; compose_cmd ps ;;
  logs)      ensure_in_repo; compose_cmd logs -f --tail=100 ;;
  restart)   ensure_in_repo; compose_cmd restart ;;
  stop)      ensure_in_repo; compose_cmd stop ;;
  uninstall) cmd_uninstall ;;
  -h|--help|help) show_help ;;
  *) err "未知命令: ${ACTION}"; show_help; exit 1 ;;
esac
