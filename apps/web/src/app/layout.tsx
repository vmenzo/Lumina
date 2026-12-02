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
        {/*
          In-app launch splash: iOS is unreliable at honoring
          apple-touch-startup-image (identical correct setups are ignored
          on some installs), so the page itself shows the logo while it
          loads. Rendered as raw HTML (not React-managed) so the inline
          script can remove it without tripping hydration. Only shown
          when launched as an installed app; otherwise removed at once.
        */}
        <div
          dangerouslySetInnerHTML={{
            __html: `<div id="lumina-launch-splash" style="display:none;position:fixed;inset:0;z-index:9999;background:#0A0A0C;align-items:center;justify-content:center;flex-direction:column;gap:18px;"><img src="/icon-192.png" alt="" style="width:120px;height:120px;border-radius:28px;display:block;" /><div style="color:#F4F4F5;font-size:28px;font-weight:700;">Lumina</div></div><script>(function(){var el=document.getElementById('lumina-launch-splash');if(!el)return;var standalone=window.matchMedia('(display-mode: standalone)').matches||window.navigator.standalone===true;if(!standalone){el.remove();return;}el.style.display='flex';var done=false;function hide(){if(done)return;done=true;el.style.transition='opacity 0.35s ease';el.style.opacity='0';setTimeout(function(){el.remove();},400);}window.addEventListener('load',function(){setTimeout(hide,250);});setTimeout(hide,1500);})();</script>`,
          }}
        />
        <AppShell>{children}</AppShell>
      </body>
    </html>
  );
}
