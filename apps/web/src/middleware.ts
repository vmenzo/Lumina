// 请求时反代：INTERNAL_API_URL 在请求到达时才读取，不在 next build 时固化，
// 因此容器启动/重启时改环境变量即生效，无需重新构建。
// 未配置时明确返回错误，而不是把请求打到错误的默认地址。
import { NextRequest, NextResponse } from 'next/server';

// 认证入口路径（登录/注册/刷新/OAuth 都走这里）：API 未配置时返回 503 +
// 机器可读的 JSON 错误码，request() 会把 data.error 作为提示显示，
// 用户看到的是“服务端未配置 API 地址”而不是笼统的请求失败；
// OAuth 入口是浏览器直接导航，同样能看到明确的错误文本。
const AUTH_PATH_PREFIXES = ['/api/v1/auth/'];

function apiNotConfiguredResponse(req: NextRequest): Response {
  const message = 'Lumina API 未配置：请设置 INTERNAL_API_URL 环境变量';
  if (AUTH_PATH_PREFIXES.some((p) => req.nextUrl.pathname.startsWith(p))) {
    return new Response(
      JSON.stringify({ status: 'error', code: 'api_not_configured', error: message }),
      { status: 503, headers: { 'Content-Type': 'application/json; charset=utf-8' } },
    );
  }
  return new Response(message, {
    status: 502,
    headers: { 'Content-Type': 'text/plain; charset=utf-8' },
  });
}

export function middleware(req: NextRequest) {
  const apiBase = process.env.INTERNAL_API_URL;
  if (!apiBase) {
    return apiNotConfiguredResponse(req);
  }
  let target: URL;
  try {
    target = new URL(
      `${apiBase.replace(/\/+$/, '')}${req.nextUrl.pathname}${req.nextUrl.search}`
    );
  } catch {
    // INTERNAL_API_URL 无效（如缺 scheme）：new URL 抛错本会变成 500，
    // 这里明确返回 502，语义与“上游不可用”一致。
    return new Response('Lumina API 地址无效：请检查 INTERNAL_API_URL 环境变量', {
      status: 502,
      headers: { 'Content-Type': 'text/plain; charset=utf-8' },
    });
  }
  return NextResponse.rewrite(target);
}

export const config = {
  matcher: ['/api/:path*', '/raw/:path*', '/webdav/:path*'],
};
