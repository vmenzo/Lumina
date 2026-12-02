import type { Metadata, Viewport } from 'next';
import { headers } from 'next/headers';
import './globals.css';
import { AppShell } from '@/components/AppShell';
import { detectLocaleFromHeader, translate } from '@/i18n/core';
import { appleStartupImages } from './apple-splash';

/** Initial title/description follow the request's Accept-Language;
 * the client takes over after hydration (saved preference wins there). */
export async function generateMetadata(): Promise<Metadata> {
  const locale = detectLocaleFromHeader((await headers()).get('accept-language'));
  return {
    title: {
      default: translate(locale, 'meta.title'),
      template: '%s · Lumina',
    },
    description: translate(locale, 'meta.description'),
    applicationName: 'Lumina',
    manifest: '/manifest.json',
    icons: {
      icon: [
        { url: '/icon.svg', type: 'image/svg+xml' },
        { url: '/favicon.ico', sizes: '16x16 32x32 48x48' },
        { url: '/icon-192.png', sizes: '192x192', type: 'image/png' },
        { url: '/icon-512.png', sizes: '512x512', type: 'image/png' },
      ],
      shortcut: [{ url: '/favicon.ico' }],
      apple: [{ url: '/apple-touch-icon.png', sizes: '180x180', type: 'image/png' }],
    },
    appleWebApp: {
      capable: true,
      statusBarStyle: 'black-translucent',
      title: 'Lumina',
      startupImage: appleStartupImages,
    },
    other: {
      // Android/Chromium equivalent of apple-mobile-web-app-capable.
      'mobile-web-app-capable': 'yes',
      // Next 15 only emits mobile-web-app-capable; iOS still reads the
      // Apple-prefixed one for standalone launch and startup images.
      'apple-mobile-web-app-capable': 'yes',
      'msapplication-TileColor': '#6366F1',
    },
    formatDetection: {
      telephone: false,
      email: false,
      address: false,
    },
  };
}

export const viewport: Viewport = {
  width: 'device-width',
  initialScale: 1,
  maximumScale: 5,
  viewportFit: 'cover',
  themeColor: [
    { media: '(prefers-color-scheme: light)', color: '#F9F9F8' },
    { media: '(prefers-color-scheme: dark)', color: '#0A0A0C' },
  ],
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="zh-CN" className="dark" suppressHydrationWarning>
      <head>
        {/* Apply the saved theme before first paint so light-mode users don't see a dark flash. */}
        <script
          dangerouslySetInnerHTML={{
            __html:
              "try{if(localStorage.getItem('lumina_theme')==='light')document.documentElement.classList.remove('dark')}catch(e){}",
          }}
        />
      </head>
      <body className="min-h-[100dvh] bg-[#F9F9F8] text-[#111113] dark:bg-[#0A0A0C] dark:text-[#F4F4F5] antialiased overflow-x-clip">
        <AppShell>{children}</AppShell>
      </body>
    </html>
  );
}
