// Reads images/links that the service worker stored after the installed PWA
// received an OS share (Web Share Target, see public/sw.js). Entries are
// removed as they are read; anything older than a day is discarded.
const SHARE_INBOX = 'lumina-share-inbox';
const MAX_AGE_MS = 24 * 60 * 60 * 1000;

export interface SharedPayload {
  files: File[];
  url: string;
}

export async function takeSharedPayload(): Promise<SharedPayload> {
  const empty: SharedPayload = { files: [], url: '' };
  if (typeof window === 'undefined' || !('caches' in window)) return empty;
  try {
    if (!(await caches.has(SHARE_INBOX))) return empty;
    const cache = await caches.open(SHARE_INBOX);
    const requests = await cache.keys();
    const files: File[] = [];
    let url = '';
    for (const req of requests) {
      const res = await cache.match(req);
      await cache.delete(req);
      if (!res) continue;
      const sharedAt = Number(res.headers.get('X-Shared-At') || 0);
      if (!sharedAt || Date.now() - sharedAt > MAX_AGE_MS) continue;
      if (res.headers.get('X-Share-Kind') === 'url') {
        url = url || (await res.text()).trim();
        continue;
      }
      const blob = await res.blob();
      let name = 'shared-image';
      try {
        name = decodeURIComponent(res.headers.get('X-File-Name') || name);
      } catch {
        /* keep default */
      }
      files.push(new File([blob], name, { type: blob.type || res.headers.get('Content-Type') || '' }));
    }
    return { files, url };
  } catch {
    return empty;
  }
}
