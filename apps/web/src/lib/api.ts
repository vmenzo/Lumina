import { generateThumbHashFromFile } from '@/lib/thumbhash';
import { t } from '@/i18n';
import type { Album, APIToken, Asset, AuditLog, InviteCode, RolePolicy, User, WatermarkPreset } from '@/types';

const TOKEN_KEY = 'lumina_auth_token';

export type AISettings = {
  enabled: boolean;
  api_base: string;
  model: string;
  api_key_set: boolean;
};

export type AISettingsUpdate = {
  enabled: boolean;
  api_base: string;
  model: string;
  api_key?: string;
  clear_api_key?: boolean;
};

export type SMTPSettings = {
  enabled: boolean;
  host: string;
  port: number;
  encryption: 'auto' | 'tls' | 'starttls' | 'none';
  username: string;
  from: string;
  password_set: boolean;
};

export type SMTPSettingsUpdate = Omit<SMTPSettings, 'password_set'> & {
  password?: string;
  clear_password?: boolean;
};

export type StorageProfile = {
  id: number; name: string; provider: string; endpoint: string; region: string;
  bucket: string; access_key_id: string; secret_key_set: boolean; public_url: string;
  is_active: boolean; is_default: boolean; secret_access_key?: string;
};
export type StorageEngineOption = { name: string; label: string };

export type MetricsSummary = {
  runtime: { goroutines: number; heap_alloc_bytes: number; heap_sys_bytes: number; gc_cycles: number };
  db_pool: { total: number; idle: number; acquired: number; max: number; acquire_total: number; empty_acquire_total: number };
  app: { users: number; assets: number; objects: number; pending_mod: number; total_views: number; local_bytes: number; r2_bytes: number; saved_bytes: number };
};

export type DuplicateAsset = {
  asset_id: number; short_code: string; user_id: number | null; username: string;
  original_name: string; visibility: string; created_at: string;
  in_trash: boolean; keep: boolean; thumb_url: string; direct_url: string;
};

export type DuplicateGroup = {
  object_id: number; sha256: string; size_bytes: number; mime_type: string;
  moderation_status: string; ref_count: number; keep_asset_id: number;
  assets: DuplicateAsset[]; delete_count: number; reclaimable_bytes: number;
};

export type DuplicatesScanResult = {
  groups: DuplicateGroup[]; total_groups: number;
  total_extra_assets: number; total_reclaimable_bytes: number;
};

export type DuplicatesCleanupResult = DuplicatesScanResult & {
  dry_run: boolean; deleted_assets: number; freed_bytes: number; orphan_objects_deleted: number;
};

export function getToken(): string | null {
  if (typeof window === 'undefined') return null;
  return localStorage.getItem(TOKEN_KEY);
}

export function setToken(t: string | null) {
  if (typeof window === 'undefined') return;
  if (t) localStorage.setItem(TOKEN_KEY, t);
  else localStorage.removeItem(TOKEN_KEY);
}

let refreshingPromise: Promise<string | null> | null = null;

async function silentRefreshToken(): Promise<string | null> {
  if (!refreshingPromise) {
    refreshingPromise = fetch('/api/v1/auth/refresh', {
      method: 'POST',
      credentials: 'include',
    })
      .then(async (r) => {
        if (!r.ok) return null;
        const d = await r.json().catch(() => ({}));
        if (d.token) {
          setToken(d.token);
          return d.token as string;
        }
        return null;
      })
      .catch(() => null)
      .finally(() => {
        refreshingPromise = null;
      });
  }
  return refreshingPromise;
}

async function request<T>(path: string, opts: RequestInit = {}, retried = false): Promise<T> {
  const headers: Record<string, string> = {
    ...((opts.headers as Record<string, string>) || {}),
  };
  const token = getToken();
  if (token) headers['Authorization'] = `Bearer ${token}`;
  if (!(opts.body instanceof FormData) && opts.body && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json';
  }
  const res = await fetch(path, { ...opts, headers, credentials: 'include' });
  if (res.status === 401 && !retried && !path.startsWith('/api/v1/auth/') && !path.startsWith('/api/v1/share/')) {
    const fresh = await silentRefreshToken();
    if (fresh) {
      return request<T>(path, opts, true);
    }
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const err = new Error(data.error || t('api.requestFailed', { status: res.status })) as Error & { status?: number; data?: unknown };
    err.status = res.status;
    err.data = data;
    throw err;
  }
  return data as T;
}

// SHA-256 纯 JS 实现：仅在 crypto.subtle 不可用时使用。
// WebCrypto 只在安全环境（HTTPS / localhost）下可用，HTTP 直连 IP 时
// crypto.subtle 为 undefined，上传前算哈希会直接报错。纯 JS 实现与
// crypto.subtle.digest('SHA-256') 输出一致，只是大文件会慢一些。
const SHA256_K = [
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
];
const SHA256_H0 = [0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19];

function sha256Rotr(x: number, n: number): number {
  return (x >>> n) | (x << (32 - n));
}

class Sha256 {
  private h = [...SHA256_H0];
  private buf = new Uint8Array(64);
  private bufLen = 0;
  private totalLen = 0;

  private compress(block: Uint8Array): void {
    const w = new Array<number>(64);
    for (let i = 0; i < 16; i++) {
      w[i] = (block[i * 4] << 24) | (block[i * 4 + 1] << 16) | (block[i * 4 + 2] << 8) | block[i * 4 + 3];
    }
    for (let i = 16; i < 64; i++) {
      const s0 = sha256Rotr(w[i - 15], 7) ^ sha256Rotr(w[i - 15], 18) ^ (w[i - 15] >>> 3);
      const s1 = sha256Rotr(w[i - 2], 17) ^ sha256Rotr(w[i - 2], 19) ^ (w[i - 2] >>> 10);
      w[i] = (s1 + w[i - 7] + s0 + w[i - 16]) | 0;
    }
    let a = this.h[0], b = this.h[1], c = this.h[2], d = this.h[3];
    let e = this.h[4], f = this.h[5], g = this.h[6], h = this.h[7];
    for (let i = 0; i < 64; i++) {
      const S1 = sha256Rotr(e, 6) ^ sha256Rotr(e, 11) ^ sha256Rotr(e, 25);
      const ch = (e & f) ^ (~e & g);
      const temp1 = (h + S1 + ch + SHA256_K[i] + w[i]) | 0;
      const S0 = sha256Rotr(a, 2) ^ sha256Rotr(a, 13) ^ sha256Rotr(a, 22);
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const temp2 = (S0 + maj) | 0;
      h = g; g = f; f = e; e = (d + temp1) | 0; d = c; c = b; b = a; a = (temp1 + temp2) | 0;
    }
    this.h[0] = (this.h[0] + a) | 0;
    this.h[1] = (this.h[1] + b) | 0;
    this.h[2] = (this.h[2] + c) | 0;
    this.h[3] = (this.h[3] + d) | 0;
    this.h[4] = (this.h[4] + e) | 0;
    this.h[5] = (this.h[5] + f) | 0;
    this.h[6] = (this.h[6] + g) | 0;
    this.h[7] = (this.h[7] + h) | 0;
  }

  update(data: Uint8Array): void {
    this.totalLen += data.length;
    let offset = 0;
    if (this.bufLen > 0) {
      const need = 64 - this.bufLen;
      const take = Math.min(need, data.length);
      this.buf.set(data.subarray(0, take), this.bufLen);
      this.bufLen += take;
      offset += take;
      if (this.bufLen === 64) {
        this.compress(this.buf);
        this.bufLen = 0;
      }
    }
    while (offset + 64 <= data.length) {
      this.compress(data.subarray(offset, offset + 64));
      offset += 64;
    }
    if (offset < data.length) {
      this.buf.set(data.subarray(offset), 0);
      this.bufLen = data.length - offset;
    }
  }

  digest(): string {
    const totalBits = this.totalLen * 8;
    const bitLenHigh = Math.floor(totalBits / 4294967296);
    const bitLenLow = totalBits % 4294967296;
    const zeroCount = (56 - ((this.totalLen + 1) % 64) + 64) % 64;
    const tail = new Uint8Array(1 + zeroCount + 8);
    tail[0] = 0x80;
    tail[1 + zeroCount] = (bitLenHigh >>> 24) & 0xff;
    tail[2 + zeroCount] = (bitLenHigh >>> 16) & 0xff;
    tail[3 + zeroCount] = (bitLenHigh >>> 8) & 0xff;
    tail[4 + zeroCount] = bitLenHigh & 0xff;
    tail[5 + zeroCount] = (bitLenLow >>> 24) & 0xff;
    tail[6 + zeroCount] = (bitLenLow >>> 16) & 0xff;
    tail[7 + zeroCount] = (bitLenLow >>> 8) & 0xff;
    tail[8 + zeroCount] = bitLenLow & 0xff;
    let offset = 0;
    if (this.bufLen > 0) {
      const need = 64 - this.bufLen;
      const take = Math.min(need, tail.length);
      this.buf.set(tail.subarray(0, take), this.bufLen);
      this.bufLen += take;
      offset += take;
      if (this.bufLen === 64) {
        this.compress(this.buf);
        this.bufLen = 0;
      }
    }
    while (offset + 64 <= tail.length) {
      this.compress(tail.subarray(offset, offset + 64));
      offset += 64;
    }
    if (offset < tail.length) {
      this.buf.set(tail.subarray(offset), 0);
      this.bufLen = tail.length - offset;
    }
    return this.h.map((x) => (x >>> 0).toString(16).padStart(8, '0')).join('');
  }
}

export async function sha256File(file: Blob): Promise<string> {
  if (typeof crypto !== 'undefined' && crypto.subtle) {
    const buf = await file.arrayBuffer();
    const digest = await crypto.subtle.digest('SHA-256', buf);
    return Array.from(new Uint8Array(digest))
      .map((b) => b.toString(16).padStart(2, '0'))
      .join('');
  }
  // 非安全环境（HTTP）下 WebCrypto 不可用，分块用纯 JS 计算，避免大文件卡死页面
  return sha256FileStreamed(file);
}

// 分块流式 SHA-256：每次只读 1MB 切片喂给增量哈希器，整文件永不进内存。
// 大文件（>10MB）走分片上传前用它算哈希，避免 HTTPS 下 file.arrayBuffer()
// 一次性读入整个文件冻住/爆掉浏览器标签页。
// signal 可选：传入 AbortSignal 后，每片开始前检查，可中途取消长哈希。
export async function sha256FileStreamed(file: Blob, signal?: AbortSignal): Promise<string> {
  const hasher = new Sha256();
  const CHUNK_SIZE = 1024 * 1024;
  for (let offset = 0; offset < file.size; offset += CHUNK_SIZE) {
    signal?.throwIfAborted();
    const chunk = await file.slice(offset, offset + CHUNK_SIZE).arrayBuffer();
    hasher.update(new Uint8Array(chunk));
    await new Promise((resolve) => setTimeout(resolve, 0));
  }
  return hasher.digest();
}

export async function compressImageClient(
  file: File,
  quality: number,
  convertWebP: boolean,
  maxWidth = 0
): Promise<File> {
  if (!file.type.startsWith('image/') || file.type === 'image/gif' || file.type === 'image/svg+xml') {
    return file;
  }
  const bmp = await createImageBitmap(file);
  let targetW = bmp.width;
  let targetH = bmp.height;
  if (maxWidth > 0 && bmp.width > maxWidth) {
    targetW = maxWidth;
    targetH = Math.round((bmp.height * maxWidth) / bmp.width);
  }
  const canvas = document.createElement('canvas');
  canvas.width = targetW;
  canvas.height = targetH;
  const ctx = canvas.getContext('2d');
  if (!ctx) return file;
  const targetMime = convertWebP ? 'image/webp' : file.type === 'image/png' && quality < 0.98 ? 'image/jpeg' : file.type;
  if (targetMime === 'image/jpeg') {
    ctx.fillStyle = '#ffffff';
    ctx.fillRect(0, 0, targetW, targetH);
  }
  ctx.drawImage(bmp, 0, 0, targetW, targetH);
  const blob: Blob | null = await new Promise((resolve) => canvas.toBlob(resolve, targetMime, quality));
  if (!blob) return file;
  const ext = targetMime === 'image/webp' ? '.webp' : targetMime === 'image/jpeg' ? '.jpg' : '';
  const name = ext ? file.name.replace(/\.[^.]+$/, '') + ext : file.name;
  return new File([blob], name, { type: targetMime });
}


export async function applyWatermarkClient(file: File, wp: WatermarkPreset): Promise<File> {
  if (!file.type.startsWith('image/') || file.type === 'image/gif' || file.type === 'image/svg+xml') {
    return file;
  }
  const bmp = await createImageBitmap(file);
  const canvas = document.createElement('canvas');
  canvas.width = bmp.width;
  canvas.height = bmp.height;
  const ctx = canvas.getContext('2d');
  if (!ctx) return file;
  ctx.drawImage(bmp, 0, 0);

  const opacity = wp.opacity > 0 && wp.opacity <= 1 ? wp.opacity : 0.55;
  ctx.globalAlpha = opacity;

  const getCoords = (w: number, h: number) => {
    const margin = Math.max(20, Math.round(canvas.width * 0.03));
    const ox = wp.offset_x || 0;
    const oy = wp.offset_y || 0;
    switch (wp.position) {
      case 'nowe': return [margin + ox, margin + oy];
      case 'no': return [(canvas.width - w) / 2 + ox, margin + oy];
      case 'noea': return [canvas.width - w - margin + ox, margin + oy];
      case 'we': return [margin + ox, (canvas.height - h) / 2 + oy];
      case 'ce': return [(canvas.width - w) / 2 + ox, (canvas.height - h) / 2 + oy];
      case 'ea': return [canvas.width - w - margin + ox, (canvas.height - h) / 2 + oy];
      case 'sowe': return [margin + ox, canvas.height - h - margin + oy];
      case 'so': return [(canvas.width - w) / 2 + ox, canvas.height - h - margin + oy];
      default: return [canvas.width - w - margin + ox, canvas.height - h - margin + oy];
    }
  };

  if (wp.mode === 'image' && wp.image_url) {
    try {
      const img = await new Promise<HTMLImageElement>((resolve, reject) => {
        const el = new Image();
        el.crossOrigin = 'anonymous';
        el.onload = () => resolve(el);
        el.onerror = reject;
        el.src = wp.image_url!;
      });
      const tw = Math.max(32, Math.round(canvas.width * (wp.scale || 0.22)));
      const th = Math.max(16, Math.round((img.height * tw) / Math.max(1, img.width)));
      const drawOne = (cx: number, cy: number) => {
        ctx.save();
        ctx.translate(cx + tw / 2, cy + th / 2);
        ctx.rotate(((wp.angle || 0) * Math.PI) / 180);
        ctx.drawImage(img, -tw / 2, -th / 2, tw, th);
        ctx.restore();
      };
      if (wp.tiled) {
        const sx = tw + Math.max(60, Math.round(canvas.width / 6));
        const sy = th + Math.max(60, Math.round(canvas.height / 6));
        for (let y = 24; y < canvas.height; y += sy) {
          for (let x = 24; x < canvas.width; x += sx) drawOne(x, y);
        }
      } else {
        const [x, y] = getCoords(tw, th);
        drawOne(x, y);
      }
    } catch {
      // Fallback if CORS blocks remote logo
    }
  } else {
    const text = wp.text_content || '© Lumina Gallery';
    const fontPx = Math.max(14, Math.round((wp.font_size || 24) * Math.max(1, canvas.width / 1000)));
    ctx.font = `600 ${fontPx}px -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif`;
    ctx.fillStyle = wp.text_color || '#FFFFFF';
    ctx.shadowColor = 'rgba(0,0,0,0.45)';
    ctx.shadowBlur = 4;
    ctx.textBaseline = 'top';
    const metrics = ctx.measureText(text);
    const tw = metrics.width;
    const th = fontPx * 1.2;
    const drawText = (x: number, y: number) => {
      ctx.save();
      ctx.translate(x + tw / 2, y + th / 2);
      ctx.rotate(((wp.angle || 0) * Math.PI) / 180);
      ctx.fillText(text, -tw / 2, -th / 2);
      ctx.restore();
    };
    if (wp.tiled) {
      const sx = Math.round(tw + Math.max(80, canvas.width / 5));
      const sy = Math.round(th + Math.max(80, canvas.height / 5));
      for (let y = 24; y < canvas.height; y += sy) {
        for (let x = 24; x < canvas.width; x += sx) drawText(x, y);
      }
    } else {
      const [x, y] = getCoords(tw, th);
      drawText(x, y);
    }
  }

  const blob: Blob | null = await new Promise((resolve) => canvas.toBlob(resolve, file.type || 'image/jpeg', 0.92));
  if (!blob) return file;
  return new File([blob], file.name, { type: blob.type });
}

export type BatchLinkFormat = 'direct' | 'markdown' | 'markdown_link' | 'html' | 'bbcode' | 'webp';

export function formatAssetLinksBatch(assets: Asset[], fmt: BatchLinkFormat): string {
  return assets
    .map((a) => {
      switch (fmt) {
        case 'markdown':
          return `![${a.original_name}](${a.direct_url})`;
        case 'markdown_link':
          return `[![${a.original_name}](${a.thumb_url || a.direct_url})](${a.share_url})`;
        case 'html':
          return `<img src="${a.direct_url}" alt="${a.original_name}" />`;
        case 'bbcode':
          return `[img]${a.direct_url}[/img]`;
        case 'webp':
          return a.webp_url || a.direct_url;
        default:
          return a.direct_url;
      }
    })
    .join('\n');
}

export interface DirectUploadOptions {
  engine?: string;
  album_id?: number | null;
  visibility?: 'public' | 'unlisted' | 'private' | 'password';
  password?: string;
  expire_hours?: number;
  strip_gps?: boolean;
  client_compress?: boolean;
  quality?: number;
  max_width?: number;
  convert_webp?: boolean;
  watermark_preset?: WatermarkPreset | null;
  custom_alias?: string;
  onProgress?: (pct: number, stage: string) => void;
  // Called when the file is too large for browser-side transforms: the
  // selected watermark/compression/WebP/width-limit are silently skipped
  // for files over the chunk threshold unless the caller surfaces this.
  onTransformSkipped?: (names: string[]) => void;
  // 可选取消信号：传给大文件流式哈希与分片循环，调用方可中途取消上传。
  // 注意：在途中的单个分片 PUT 不会被中断，只在片与片之间检查。
  signal?: AbortSignal;
}

const CHUNK_THRESHOLD = 10 * 1024 * 1024;
const CHUNK_SIZE = 5 * 1024 * 1024;

async function uploadChunkedFile(file: File, hash: string, thumbhash: string, opts: DirectUploadOptions): Promise<{ asset: Asset; instant: boolean }> {
  const totalParts = Math.ceil(file.size / CHUNK_SIZE);
  opts.onProgress?.(20, t('upload.chunkInit', { count: totalParts }));
  const init = await request<{ upload_id?: string; instant?: boolean; asset?: Asset }>('/api/v1/upload/chunked/init', {
    method: 'POST',
    body: JSON.stringify({
      sha256: hash,
      filename: file.name,
      mime_type: file.type || 'image/jpeg',
      total_size: file.size,
      chunk_size: CHUNK_SIZE,
      total_parts: totalParts,
      engine: opts.engine || 'smart',
      album_id: opts.album_id ?? null,
      visibility: opts.visibility || 'public',
      password: opts.password || '',
      expire_hours: opts.expire_hours || 0,
      strip_gps: opts.strip_gps ?? true,
      custom_alias: opts.custom_alias || '',
    }),
  });

  if (init.instant && init.asset) {
    opts.onProgress?.(100, t('upload.instant'));
    return { asset: init.asset, instant: true };
  }
  if (!init.upload_id) throw new Error(t('upload.noChunkSession'));

  let token = getToken();
  for (let i = 0; i < totalParts; i++) {
    opts.signal?.throwIfAborted();
    const partNum = i + 1;
    const slice = file.slice(i * CHUNK_SIZE, Math.min((i + 1) * CHUNK_SIZE, file.size));
    let ok = false;
    for (let attempt = 0; attempt < 3 && !ok; attempt++) {
      const res = await fetch(`/api/v1/upload/chunked/${init.upload_id}/part/${partNum}`, {
        method: 'PUT',
        headers: token ? { Authorization: `Bearer ${token}` } : {},
        body: slice,
      });
      if (res.status === 401) {
        const fresh = await silentRefreshToken();
        if (fresh) {
          token = fresh;
          continue;
        }
      }
      if (res.ok) ok = true;
    }
    if (!ok) throw new Error(t('upload.chunkFailed', { part: partNum }));
    const pct = Math.round(25 + (partNum / totalParts) * 65);
    opts.onProgress?.(pct, t('upload.chunkProgress', { part: partNum, total: totalParts }));
  }

  opts.onProgress?.(95, t('upload.chunkMerge'));
  const fin = await request<{ asset: Asset }>(`/api/v1/upload/chunked/${init.upload_id}/complete`, {
    method: 'POST',
    body: JSON.stringify({ thumbhash }),
  });
  opts.onProgress?.(100, t('upload.chunkDone'));
  return { asset: fin.asset, instant: false };
}

export async function directUploadFile(rawFile: File, opts: DirectUploadOptions = {}): Promise<{ asset: Asset; instant: boolean }> {
  // >10MB 先分流：分片上传前不在浏览器里整图全解码。客户端水印
  // （applyWatermarkClient）与压缩（compressImageClient）都要
  // createImageBitmap 全分辨率解码，大文件会冻住/爆掉标签页，因此
  // 大文件跳过这两步直接走分片上传；≤10MB 行为保持不变。
  // 已知缺口：服务端 ChunkedComplete 不做水印/压缩，>10MB 文件的
  // 水印与客户端压缩会被跳过，需服务端后续支持才有对等能力。
  // ThumbHash 不跳过：分片 complete 需要它，generateThumbHashFromFile
  // 已改为解码时直接降采样到 ≤100px，不再物化全分辨率位图。
  // 分片 init 自带秒传检查，不再先做一次性全文件哈希。
  if (rawFile.size > CHUNK_THRESHOLD) {
    // Browser-side transforms need the whole decoded image in memory, so
    // files over the threshold go chunked with transforms skipped. This
    // used to be a single fleeting progress line: report it through the
    // callback too, so the UI can keep a persistent warning on the item.
    const skipped: string[] = [];
    if (opts.watermark_preset) skipped.push(t('upload.skipWatermark', { name: opts.watermark_preset.name }));
    if (opts.client_compress) skipped.push(t('upload.skipCompress'));
    if (opts.convert_webp) skipped.push(t('upload.skipWebp'));
    if (opts.max_width && opts.max_width > 0) skipped.push(t('upload.skipMaxWidth', { width: opts.max_width }));
    if (skipped.length > 0) {
      opts.onTransformSkipped?.(skipped);
      opts.onProgress?.(2, t('upload.largeSkipped', { list: skipped.join(t('common.listSeparator')) }));
    }
    opts.onProgress?.(10, t('upload.hashingLarge'));
    const chunkedHash = await sha256FileStreamed(rawFile, opts.signal);
    const chunkedThumbhash = await generateThumbHashFromFile(rawFile);
    return uploadChunkedFile(rawFile, chunkedHash, chunkedThumbhash, opts);
  }

  let file = rawFile;
  if (opts.watermark_preset) {
    opts.onProgress?.(4, t('upload.applyingWatermark', { name: opts.watermark_preset.name }));
    file = await applyWatermarkClient(file, opts.watermark_preset);
  }
  if (opts.client_compress || opts.convert_webp || (opts.max_width && opts.max_width > 0)) {
    opts.onProgress?.(5, t('upload.compressing'));
    file = await compressImageClient(file, opts.quality ?? 0.85, !!opts.convert_webp, opts.max_width ?? 0);
  }

  opts.onProgress?.(15, t('upload.hashing'));
  const [hash, thumbhash] = await Promise.all([sha256File(file), generateThumbHashFromFile(file)]);

  // Chunked init performs its own instant-dedup check and consumes one upload
  // allowance. Do not precheck first and charge the same file twice.
  opts.onProgress?.(25, t('upload.precheck'));
  const pre = await request<{
    instant: boolean;
    asset?: Asset;
    intent_id?: string;
    upload?: { url: string; method: string; headers: Record<string, string>; engine: string };
  }>('/api/v1/upload/precheck', {
    method: 'POST',
    body: JSON.stringify({
      sha256: hash,
      filename: file.name,
      mime_type: file.type || 'image/jpeg',
      size_bytes: file.size,
      engine: opts.engine || 'smart',
      album_id: opts.album_id ?? null,
      visibility: opts.visibility || 'public',
      password: opts.password || '',
      expire_hours: opts.expire_hours || 0,
      strip_gps: opts.strip_gps ?? true,
      custom_alias: opts.custom_alias || '',
    }),
  });

  if (pre.instant && pre.asset) {
    opts.onProgress?.(100, t('upload.instant'));
    return { asset: pre.asset, instant: true };
  }
  if (!pre.upload || !pre.intent_id) {
    throw new Error(t('upload.noUploadTicket'));
  }

  opts.onProgress?.(35, t('upload.uploadingTo', { engine: pre.upload.engine === 'local' ? t('storage.local') : pre.upload.engine }));
  await new Promise<void>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open(pre.upload!.method, pre.upload!.url, true);
    Object.entries(pre.upload!.headers || {}).forEach(([k, v]) => xhr.setRequestHeader(k, v));
    xhr.upload.onprogress = (ev) => {
      if (ev.lengthComputable) {
        const pct = Math.round(35 + (ev.loaded / ev.total) * 55);
        opts.onProgress?.(pct, t('upload.uploadingPct', { pct: Math.round((ev.loaded / ev.total) * 100) }));
      }
    };
    xhr.onload = () => (xhr.status >= 200 && xhr.status < 300 ? resolve() : reject(new Error(t('upload.directFailed', { status: xhr.status }))));
    xhr.onerror = () => reject(new Error(t('upload.networkCors')));
    xhr.send(file);
  });

  opts.onProgress?.(95, t('upload.finalizing'));
  const fin = await request<{ asset: Asset }>('/api/v1/upload/complete', {
    method: 'POST',
    body: JSON.stringify({ intent_id: pre.intent_id, thumbhash }),
  });
  opts.onProgress?.(100, t('upload.complete'));
  return { asset: fin.asset, instant: false };
}

export interface AnalyticsTrendPoint {
  date: string;
  uploads: number;
  views: number;
  bytes: number;
}

export interface MimeBreakdown {
  mime: string;
  count: number;
  bytes: number;
}

export const api = {
  login: (identifier: string, password: string, totp_code = '') =>
    request<{ token?: string; user?: User; require_2fa?: boolean; message?: string; code?: string; email?: string }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ identifier, password, totp_code }),
    }),
  register: (username: string, email: string, password: string, invite_code = '') =>
    request<{ token?: string; user?: User; email_verification_required?: boolean; email?: string; mail_sent?: boolean; message?: string; resend_after_seconds?: number }>('/api/v1/auth/register', {
      method: 'POST',
      body: JSON.stringify({ username, email, password, invite_code }),
    }),
  sendEmailVerification: (email: string) =>
    request<{ ok: boolean; message: string; resend_after_seconds?: number }>('/api/v1/auth/verify-email/send', {
      method: 'POST',
      body: JSON.stringify({ email }),
    }),
  verifyEmail: (email: string, code: string) =>
    request<{ token?: string; user?: User; ok?: boolean; email_verified?: boolean; message?: string }>('/api/v1/auth/verify-email', {
      method: 'POST',
      body: JSON.stringify({ email, code }),
    }),
  refreshSession: () => request<{ token: string; user: User }>('/api/v1/auth/refresh', { method: 'POST' }),
  logout: () => request('/api/v1/auth/logout', { method: 'POST' }),
  forgotPassword: (email: string) =>
    request<{ ok: boolean; message: string; resend_after_seconds?: number }>('/api/v1/auth/forgot-password', {
      method: 'POST',
      body: JSON.stringify({ email }),
    }),
  resetPassword: (email: string, code: string, new_password: string) =>
    request<{ ok: boolean; message: string }>('/api/v1/auth/reset-password', {
      method: 'POST',
      body: JSON.stringify({ email, code, new_password }),
    }),
  me: () => request<{ user: User; policy: RolePolicy }>('/api/v1/me'),
  myAnalytics: () =>
    request<{
      summary: Record<string, number>;
      mime_breakdown: MimeBreakdown[];
      trend: AnalyticsTrendPoint[];
      top_assets: Asset[];
    }>('/api/v1/me/analytics'),
  updateProfile: (payload: Partial<User>) =>
    request<{ user: User }>('/api/v1/me/profile', { method: 'PATCH', body: JSON.stringify(payload) }),
  changePassword: (current_password: string, new_password: string) =>
    request('/api/v1/me/password', { method: 'POST', body: JSON.stringify({ current_password, new_password }) }),
  setup2FA: () => request<{ secret: string; otpauth_url: string }>('/api/v1/me/2fa/setup', { method: 'POST' }),
  verify2FA: (code: string, enable: boolean) =>
    request<{ totp_enabled: boolean }>('/api/v1/me/2fa/verify', { method: 'POST', body: JSON.stringify({ code, enable }) }),
  listSessions: () => request<{ sessions: Array<{ id: string; user_agent: string; ip_address: string; current: boolean; created_at: string }> }>('/api/v1/me/sessions'),
  revokeSession: (id: string) => request(`/api/v1/me/sessions/${id}`, { method: 'DELETE' }),
  getTelegramBinding: () => request<{ bound: boolean; chat_id?: number; telegram_username?: string; created_at?: string }>('/api/v1/me/telegram-binding'),
  createTelegramBindCode: () => request<{ ok: boolean; code: string; expires_at: string }>('/api/v1/me/telegram-bind-code', { method: 'POST' }),
  unbindTelegram: () => request<{ ok: boolean; bound: boolean; was_bound: boolean }>('/api/v1/me/telegram-binding', { method: 'DELETE' }),

  remoteUpload: (url: string, engine: string, album_id?: number | null, visibility = 'public') =>
    request<{ instant: boolean; asset: Asset }>('/api/v1/upload/remote', {
      method: 'POST',
      body: JSON.stringify({ url, engine, album_id, visibility }),
    }),

  listAssets: (params: Record<string, string>) => {
    const qs = new URLSearchParams(params).toString();
    return request<{ assets: Asset[] }>(`/api/v1/assets${qs ? '?' + qs : ''}`);
  },
  updateAsset: (id: number, payload: Record<string, unknown>) =>
    request<{ asset: Asset }>(`/api/v1/assets/${id}`, { method: 'PATCH', body: JSON.stringify(payload) }),
  deleteAsset: (id: number, permanent = false) =>
    request(`/api/v1/assets/${id}?permanent=${permanent}`, { method: 'DELETE' }),
  restoreAsset: (id: number) => request(`/api/v1/assets/${id}/restore`, { method: 'POST' }),
  emptyTrash: () => request<{ deleted: number; freed_bytes: number }>('/api/v1/assets/trash/empty', { method: 'DELETE' }),
  migrateAsset: (id: number, target_engine: string) =>
    request<{ asset: Asset; migrated: boolean }>(`/api/v1/assets/${id}/migrate`, {
      method: 'POST',
      body: JSON.stringify({ target_engine }),
    }),
  createSignedUrl: (id: number, ttl_minutes = 60) =>
    request<{ signed_url: string; expires_at: string }>(`/api/v1/assets/${id}/signed-url`, {
      method: 'POST',
      body: JSON.stringify({ ttl_minutes }),
    }),
  buildTransformUrl: (
    id: number,
    payload: {
      width?: number;
      height?: number;
      fit?: 'fit' | 'fill' | 'auto';
      quality?: number;
      format?: 'webp' | 'avif' | 'jpg' | 'png';
      blur?: number;
      rotate?: number;
      watermark_id?: number | null;
    }
  ) =>
    request<{ url: string; markdown: string; html: string }>(`/api/v1/assets/${id}/transform`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  aiAnalyzeAsset: (id: number, options: { requireVision?: boolean } = {}) =>
    request<{ asset: Asset; caption: string; ai_tags: string[]; provider: string }>(`/api/v1/assets/${id}/ai-analyze`, {
      method: 'POST',
      body: JSON.stringify({ require_vision: options.requireVision ?? false }),
    }),
  replaceAsset: async (id: number, file: File) => {
    const fd = new FormData();
    fd.append('file', file);
    return request<{ asset: Asset; replaced: boolean }>(`/api/v1/assets/${id}/replace`, {
      method: 'POST',
      body: fd,
    });
  },
  toggleFavorite: (id: number) =>
    request<{ is_favorite: boolean }>(`/api/v1/assets/${id}/favorite`, { method: 'POST' }),
  likeShareImage: (code: string) =>
    request<{ like_count: number }>(`/api/v1/share/i/${code}/like`, { method: 'POST' }),
  siteInfo: () => request<{ site: Record<string, unknown> }>('/api/v1/site/info'),
  findSimilarAssets: (id: number) =>
    request<{ similar: Asset[] }>(`/api/v1/assets/${id}/similar`),
  batchAssets: (payload: Record<string, unknown>) =>
    request<{ processed: number }>('/api/v1/assets/batch', { method: 'POST', body: JSON.stringify(payload) }),
  downloadZip: async (ids: number[]) => {
    const doFetch = (tok: string | null) =>
      fetch('/api/v1/assets/download-zip', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          ...(tok ? { Authorization: `Bearer ${tok}` } : {}),
        },
        body: JSON.stringify({ ids }),
      });
    let res = await doFetch(getToken());
    if (res.status === 401) {
      const fresh = await silentRefreshToken();
      if (fresh) res = await doFetch(fresh);
    }
    if (!res.ok) throw new Error(t('api.zipFailed'));
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'lumina-gallery-export.zip';
    a.click();
    URL.revokeObjectURL(url);
  },

  explore: (sort = 'latest', q = '', offset = 0, limit = 40) => {
    const sp = new URLSearchParams({ sort, offset: String(offset), limit: String(limit) });
    if (q.trim()) sp.set('q', q.trim());
    return request<{ assets: Asset[]; total?: number; has_more?: boolean; site: Record<string, unknown> }>(`/api/v1/explore?${sp.toString()}`);
  },
  publicProfile: (username: string) =>
    request<{ user: User; albums: Album[]; assets: Asset[]; stats: Record<string, number> }>(`/api/v1/users/${encodeURIComponent(username)}`),
  shareImage: (code: string, password = '') =>
    request<{ asset: Asset }>(`/api/v1/share/i/${code}`, {
      headers: password ? { 'X-Share-Password': password } : {},
    }),
  shareAlbum: (slug: string, password = '') =>
    request<{ album: Album; assets: Asset[] }>(`/api/v1/share/a/${slug}`, {
      headers: password ? { 'X-Share-Password': password } : {},
    }),

  listAlbums: () => request<{ albums: Album[] }>('/api/v1/albums'),
  createAlbum: (payload: Record<string, unknown>) =>
    request<{ album: Album }>('/api/v1/albums', { method: 'POST', body: JSON.stringify(payload) }),
  updateAlbum: (id: number, payload: Record<string, unknown>) =>
    request<{ album: Album }>(`/api/v1/albums/${id}`, { method: 'PATCH', body: JSON.stringify(payload) }),
  deleteAlbum: (id: number) => request(`/api/v1/albums/${id}`, { method: 'DELETE' }),

  listTokens: () => request<{ tokens: APIToken[] }>('/api/v1/tokens'),
  createToken: (name: string, scopes: string[], expire_days = 0) =>
    request<{ token: APIToken; plain_token: string }>('/api/v1/tokens', {
      method: 'POST',
      body: JSON.stringify({ name, scopes, expire_days }),
    }),
  deleteToken: (id: number) => request(`/api/v1/tokens/${id}`, { method: 'DELETE' }),

  listWatermarks: () => request<{ presets: WatermarkPreset[] }>('/api/v1/watermarks'),
  saveWatermark: (payload: Partial<WatermarkPreset>) =>
    request<{ preset: WatermarkPreset }>('/api/v1/watermarks', { method: 'POST', body: JSON.stringify(payload) }),
  setDefaultWatermark: (id: number) => request(`/api/v1/watermarks/${id}/default`, { method: 'PATCH' }),
  deleteWatermark: (id: number) => request(`/api/v1/watermarks/${id}`, { method: 'DELETE' }),

  adminDashboard: () => request<{ stats: Record<string, number>; storage: Record<string, unknown>; queue?: Record<string, unknown> }>('/api/v1/admin/dashboard'),
  adminAnalytics: () => request<{ trend: AnalyticsTrendPoint[]; mime_breakdown: MimeBreakdown[] }>('/api/v1/admin/analytics'),
  adminMetricsSummary: () => request<MetricsSummary>('/api/v1/admin/metrics/summary'),
  adminTestStorage: () => request<{ storage: Record<string, unknown>; elapsed_ms: number }>('/api/v1/admin/storage/test', { method: 'POST' }),
  adminAISettings: () => request<AISettings>('/api/v1/admin/ai'),
  adminSaveAISettings: (payload: AISettingsUpdate) =>
    request<AISettings>('/api/v1/admin/ai', { method: 'PUT', body: JSON.stringify(payload) }),
  adminTestAI: (payload: AISettingsUpdate) =>
    request<{ ok: boolean; elapsed_ms: number; model: string }>('/api/v1/admin/ai/test', { method: 'POST', body: JSON.stringify(payload) }),
  adminMailSettings: () => request<SMTPSettings>('/api/v1/admin/mail'),
  adminSaveMailSettings: (payload: SMTPSettingsUpdate) =>
    request<SMTPSettings>('/api/v1/admin/mail', { method: 'PUT', body: JSON.stringify(payload) }),
  adminTestMail: (payload: SMTPSettingsUpdate & { to: string }) =>
    request<{ ok: boolean; to: string; elapsed_ms: number }>('/api/v1/admin/mail/test', { method: 'POST', body: JSON.stringify(payload) }),
  adminTestTelegramBot: (payload: Record<string, unknown>) =>
    request<{ ok: boolean; username: string }>('/api/v1/admin/telegram-bot/test', { method: 'POST', body: JSON.stringify(payload) }),
  adminTelegramBindings: () => request<{ bindings: Array<{ chat_id: number; user_id: number; username: string; telegram_username: string; created_at: string }> }>('/api/v1/admin/telegram-bindings'),
  adminUnbindTelegram: (chatId: number) =>
    request<{ ok: boolean; was_bound: boolean }>(`/api/v1/admin/telegram-bindings/${chatId}`, { method: 'DELETE' }),
  storageOptions: () => request<{ engines: StorageEngineOption[] }>('/api/v1/storage/options'),
  adminStorageProfiles: () => request<{ profiles: StorageProfile[] }>('/api/v1/admin/storage-profiles'),
  adminTestStorageProfile: (payload: StorageProfile) => request<{ ok: boolean; elapsed_ms: number; checks: { upload: boolean; read: boolean; delete: boolean } }>('/api/v1/admin/storage-profiles/test', { method: 'POST', body: JSON.stringify(payload) }),
  adminSaveStorageProfile: (payload: Record<string, unknown>) =>
    request('/api/v1/admin/storage-profiles', { method: 'POST', body: JSON.stringify(payload) }),
  adminDeleteStorageProfile: (id: number) =>
    request(`/api/v1/admin/storage-profiles/${id}`, { method: 'DELETE' }),
  adminUsers: () => request<{ users: User[] }>('/api/v1/admin/users'),
  adminUpdateUser: (id: number, payload: Record<string, unknown>) =>
    request(`/api/v1/admin/users/${id}`, { method: 'PATCH', body: JSON.stringify(payload) }),
  adminDeleteUser: (id: number) =>
    request<{ ok: boolean; deleted_assets: number; freed_bytes: number; orphan_objects_deleted: number }>(`/api/v1/admin/users/${id}`, { method: 'DELETE' }),
  adminPolicies: () => request<{ policies: RolePolicy[] }>('/api/v1/admin/policies'),
  adminUpdatePolicy: (role: string, payload: RolePolicy) =>
    request(`/api/v1/admin/policies/${role}`, { method: 'PUT', body: JSON.stringify(payload) }),
  adminModeration: (status = 'pending') =>
    request<{ items: Asset[] }>(`/api/v1/admin/moderation?status=${status}`),
  adminModerateAction: (objectId: number, action: 'pass' | 'block', reason = '') =>
    request(`/api/v1/admin/moderation/${objectId}`, { method: 'POST', body: JSON.stringify({ action, reason }) }),
  adminInvites: () => request<{ invites: InviteCode[] }>('/api/v1/admin/invites'),
  adminCreateInvites: (count: number, role: string, max_uses = 1, expire_days = 30) =>
    request<{ codes: string[] }>('/api/v1/admin/invites', {
      method: 'POST',
      body: JSON.stringify({ count, role, max_uses, expire_days }),
    }),
  adminSettings: () => request<{ general: Record<string, unknown>; security: Record<string, unknown>; storage: Record<string, unknown>; storage_settings?: Record<string, unknown>; telegram_bot?: Record<string, unknown> }>('/api/v1/admin/settings'),
  adminSaveSetting: (key: string, value: Record<string, unknown>) =>
    request(`/api/v1/admin/settings/${key}`, { method: 'PUT', body: JSON.stringify(value) }),
  adminLogs: () => request<{ logs: AuditLog[] }>('/api/v1/admin/logs'),
  adminRunGC: () => request<{ gc_result: Record<string, number> }>('/api/v1/admin/gc', { method: 'POST' }),
  adminDuplicates: () => request<DuplicatesScanResult>('/api/v1/admin/duplicates'),
  adminCleanupDuplicates: (dryRun: boolean) =>
    request<DuplicatesCleanupResult>('/api/v1/admin/duplicates/cleanup', {
      method: 'POST',
      body: JSON.stringify({ dry_run: dryRun }),
    }),
};

export async function copyToClipboard(text: string): Promise<boolean> {
  if (!text) return false;
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard && typeof window !== 'undefined' && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fallback below for HTTP IP deployments and iOS Safari
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.top = '-9999px';
    ta.style.left = '-9999px';
    ta.style.fontSize = '16px';
    document.body.appendChild(ta);
    ta.focus();
    ta.select();
    ta.setSelectionRange(0, text.length);
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  return `${(bytes / Math.pow(1024, i)).toFixed(i === 0 ? 0 : 2)} ${units[i]}`;
}
