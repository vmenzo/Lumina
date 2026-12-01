#!/usr/bin/env bash
set -euo pipefail
umask 077

if [ -f .env ]; then
  echo "⚠️  .env 文件已存在，跳过初始化。如需重新生成请先备份并删除 .env。"
  exit 0
fi

cp .env.example .env

gen_hex() {
  openssl rand -hex "$1" 2>/dev/null || head -c "$1" /dev/urandom | od -An -tx1 | tr -d ' \n'
}

# URL 编码（纯 bash，与 install.sh 里的 urlencode 一致）：除 [A-Za-z0-9._~-]
# 外全部转成 %XX，供 DATABASE_URL 里的密码/用户名/库名使用。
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

JWT_SECRET=$(gen_hex 32)
LOCAL_SIGN_SECRET=$(gen_hex 32)
PG_PASS=$(gen_hex 16)
REDIS_PASS=$(gen_hex 16)
IMG_KEY=$(gen_hex 32)
IMG_SALT=$(gen_hex 32)
ADMIN_PASS=$(gen_hex 18)
# 第三方凭据加密密钥（32 字节，64 位十六进制）。丢失后数据库中已保存的凭据无法恢复。
DATA_KEY=$(gen_hex 32)

# 数据库名/用户名也可能含 URL 特殊字符：同步生成编码版，供 DATABASE_URL 使用。
PG_USER=$(grep -E '^POSTGRES_USER=' .env | head -n1 | cut -d'=' -f2- || true); PG_USER="${PG_USER:-lumina}"
PG_DB=$(grep -E '^POSTGRES_DB=' .env | head -n1 | cut -d'=' -f2- || true); PG_DB="${PG_DB:-lumina}"
PG_PASS_ENCODED=$(urlencode "$PG_PASS")
PG_USER_ENCODED=$(urlencode "$PG_USER")
PG_DB_ENCODED=$(urlencode "$PG_DB")

sed -i.bak "s|^JWT_SECRET=.*|JWT_SECRET=${JWT_SECRET}|" .env
sed -i.bak "s|^LOCAL_SIGN_SECRET=.*|LOCAL_SIGN_SECRET=${LOCAL_SIGN_SECRET}|" .env
sed -i.bak "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=${PG_PASS}|" .env
sed -i.bak "s|^REDIS_PASSWORD=.*|REDIS_PASSWORD=${REDIS_PASS}|" .env
sed -i.bak "s|^IMGPROXY_KEY=.*|IMGPROXY_KEY=${IMG_KEY}|" .env
sed -i.bak "s|^IMGPROXY_SALT=.*|IMGPROXY_SALT=${IMG_SALT}|" .env
sed -i.bak "s|^ADMIN_PASSWORD=.*|ADMIN_PASSWORD=${ADMIN_PASS}|" .env
# 编码版凭据与加密密钥：有则替换，无则追加。
for kv in "POSTGRES_PASSWORD_ENCODED=${PG_PASS_ENCODED}" "POSTGRES_USER_ENCODED=${PG_USER_ENCODED}" "POSTGRES_DB_ENCODED=${PG_DB_ENCODED}" "DATA_ENCRYPTION_KEY=${DATA_KEY}"; do
  key="${kv%%=*}"; val="${kv#*=}"
  if grep -qE "^${key}=" .env; then
    sed -i.bak "s|^${key}=.*|${key}=${val}|" .env
  else
    printf '%s=%s\n' "$key" "$val" >> .env
  fi
done
rm -f .env.bak

mkdir -p data/uploads

echo "✅ 已生成安全随机密钥并写入 .env，同时创建了 data/uploads 本地存储目录。"
echo "👉 数据库连接串使用 URL 编码后的凭据（POSTGRES_*_ENCODED），密码/用户名/库名含特殊字符也不会解析失败。"
echo "👉 管理员密码: ${ADMIN_PASS}（请立即保存，只显示这一次；之后可在 .env 的 ADMIN_PASSWORD 查看）"
echo "👉 DATA_ENCRYPTION_KEY 用于加密后台保存的第三方凭据，请另行备份；丢失后这些凭据无法恢复。"
echo "👉 下一步请编辑 .env 中的 APP_DOMAIN / CDN_DOMAIN 及 R2 密钥（可选）："
echo "   nano .env"
echo "👉 生产 HTTPS 启动: docker compose --env-file .env -f deploy/docker-compose.yml up -d --build"
echo "👉 无域名 IP 体验:  docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.local.yml up -d --build"
