// Lumina service worker — bump CACHE_VERSION whenever STATIC_ASSETS change.
const CACHE_VERSION = '1.0.0';
const CACHE_NAME = `lumina-pwa-${CACHE_VERSION}`;
const OFFLINE_URL = '/offline.html';
// Files shared into the installed app (Web Share Target) wait here until the app picks them up.
const SHARE_INBOX = 'lumina-share-inbox';
const STATIC_ASSETS = [
  OFFLINE_URL,
  '/manifest.json',
  '/icon.svg',
  '/logo.png',
  '/favicon.ico',
  '/apple-touch-icon.png',
  '/icon-192.png',
  '/icon-512.png',
  '/icon-maskable-192.png',
  '/icon-maskable-512.png',
];

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(CACHE_NAME).then((cache) => cache.addAll(STATIC_ASSETS).catch(() => {}))
  );
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    (async () => {
      const keys = await caches.keys();
      await Promise.all(keys.filter((k) => k.startsWith('lumina-pwa-') && k !== CACHE_NAME).map((k) => caches.delete(k)));
      // SHARE_INBOX is intentionally kept across versions so a pending share survives an update.
      // Navigation preload lets the browser start the page request while the worker boots.
      if (self.registration.navigationPreload) {
        await self.registration.navigationPreload.enable().catch(() => {});
      }
      await self.clients.claim();
    })()
  );
});

async function offlineFallback() {
  const cached = await caches.match(OFFLINE_URL);
  return (
    cached ||
    new Response('<!doctype html><meta charset="utf-8"><title>离线</title><p style="font-family:sans-serif;padding:2rem">当前处于离线状态，请检查网络后重试。</p>', {
      status: 503,
      headers: { 'Content-Type': 'text/html; charset=utf-8' },
    })
  );
}

async function receiveShare(request) {
  try {
    const form = await request.formData();
    const cache = await caches.open(SHARE_INBOX);
    const stamp = Date.now();
    const files = form.getAll('images').filter((f) => f && typeof f === 'object' && f.size > 0);
    await Promise.all(
      files.map((file, i) =>
        cache.put(
          `/__share-inbox/${stamp}-${i}`,
          new Response(file, {
            headers: {
              'Content-Type': file.type || 'application/octet-stream',
              'X-File-Name': encodeURIComponent(file.name || `shared-${stamp}-${i}`),
              'X-Shared-At': String(stamp),
            },
          })
        )
      )
    );
    // A shared link (e.g. from a browser's share sheet) becomes a remote-fetch upload.
    const text = [form.get('url'), form.get('text'), form.get('title')].filter((v) => typeof v === 'string').join(' ');
    const link = (text.match(/https?:\/\/\S+/) || [])[0];
    if (link && files.length === 0) {
      await cache.put(`/__share-inbox/${stamp}-url`, new Response(link, { headers: { 'X-Shared-At': String(stamp), 'X-Share-Kind': 'url' } }));
    }
  } catch {
    // Fall through to the app; it simply finds an empty inbox.
  }
  return Response.redirect('/gallery?shared=1', 303);
}

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.method === 'POST' && new URL(req.url).pathname === '/share-target') {
    event.respondWith(receiveShare(req));
    return;
  }
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;
  // Never intercept API, raw image auth endpoints, or WebDAV.
  if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/raw/') || url.pathname.startsWith('/webdav')) return;

  // Page navigations: always go to the network (pages depend on the current build and session);
  // only when the network is unreachable show the cached offline page.
  if (req.mode === 'navigate') {
    event.respondWith(
      (async () => {
        try {
          const preloaded = await event.preloadResponse;
          if (preloaded) return preloaded;
          return await fetch(req);
        } catch {
          return offlineFallback();
        }
      })()
    );
    return;
  }

  // Cache-first for immutable Next.js static chunks and app icons.
  if (url.pathname.startsWith('/_next/static/') || STATIC_ASSETS.includes(url.pathname)) {
    event.respondWith(
      caches.match(req).then((cached) => {
        if (cached) return cached;
        return fetch(req).then((res) => {
          if (res.ok) {
            const clone = res.clone();
            caches.open(CACHE_NAME).then((c) => c.put(req, clone)).catch(() => {});
          }
          return res;
        });
      })
    );
  }
  // Everything else uses the browser's normal network behaviour.
});
