/** @type {import('next').NextConfig} */
const nextConfig = {
  output: 'standalone',
  compress: true,
  poweredByHeader: false,
  // Run ESLint 10 explicitly in CI and Docker; Next 15's built-in adapter
  // does not support that version's flat-config discovery.
  eslint: { ignoreDuringBuilds: true },
  images: {
    unoptimized: true,
  },
  async headers() {
    return [
      {
        source: '/sw.js',
        headers: [{ key: 'Cache-Control', value: 'no-cache, no-store, must-revalidate' }],
      },
      {
        source: '/(.*)',
        headers: [
          { key: 'X-Frame-Options', value: 'SAMEORIGIN' },
          { key: 'X-Content-Type-Options', value: 'nosniff' },
          { key: 'Referrer-Policy', value: 'strict-origin-when-cross-origin' },
          // No external scripts: Next.js needs 'unsafe-inline'/'unsafe-eval'
          // for its own hydration scripts, so those stay; images may come
          // from the R2/CDN origin (https:), QR codes (data:) and blob
          // previews (blob:). object/embed are disabled entirely.
          {
            key: 'Content-Security-Policy',
            value:
              "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self' data:; connect-src 'self' https:; frame-ancestors 'self'; base-uri 'self'; form-action 'self'; object-src 'none'",
          },
        ],
      },
    ];
  },
  // 注意：/api、/raw、/webdav 的反代在 src/middleware.ts 里请求时完成
  // （读运行时的 INTERNAL_API_URL）。不要在这里加静态 rewrites：
  // Next 15 会在 next build 时把 rewrites 固化进构建产物，容器启动时再改
  // 环境变量无效，改地址只能重新构建。
};

export default nextConfig;
