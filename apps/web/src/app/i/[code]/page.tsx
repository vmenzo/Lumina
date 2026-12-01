'use client';

import React, { useEffect, useState } from 'react';
import { useParams } from 'next/navigation';
import Link from 'next/link';
import { Lock, Copy, Eye, Clock, QrCode, Download, Camera, Heart } from 'lucide-react';
import { api, copyToClipboard, formatBytes } from '@/lib/api';
import { generateQRCodeDataURL } from '@/lib/qrcode';
import type { Asset } from '@/types';
import { useToast } from '@/context/ToastContext';
import { useI18n } from '@/i18n';

// 带密码预览时整文件读入内存的上限：超过则跳过 blob 预览，改走流式下载。
// 带密码的原图不能直接用 <img src=直链>（密码绝不能拼进 URL），旧实现
// 整文件 fetch().blob() 后转 object URL：几十 MB 的原图会让 blob 与
// 解码位图双份占内存，冻住标签页。
const PREVIEW_BLOB_LIMIT = 32 * 1024 * 1024;

// 流式下载到磁盘：fetch 带 X-Share-Password 请求头，响应体直接 pipe 到
// 用户选定的本地文件，整文件不进内存（File System Access API，仅 Chromium
// 系浏览器支持）。返回 'ok' 已保存 / 'cancelled' 用户取消 /
// 'unsupported' 浏览器无此 API / 'error' 取数或写入失败。
async function streamDownloadToDisk(
  url: string,
  filename: string,
  password: string,
): Promise<'ok' | 'cancelled' | 'unsupported' | 'error'> {
  const picker = (
    window as unknown as {
      showSaveFilePicker?: (options?: { suggestedName?: string }) => Promise<{
        createWritable: () => Promise<WritableStream>;
      }>;
    }
  ).showSaveFilePicker;
  if (typeof picker !== 'function') return 'unsupported';
  try {
    const res = await fetch(url, { headers: { 'X-Share-Password': password } });
    if (!res.ok || !res.body) return 'error';
    const handle = await picker({ suggestedName: filename });
    await res.body.pipeTo(await handle.createWritable());
    return 'ok';
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return 'cancelled';
    return 'error';
  }
}

export default function ShareImagePage() {
  const params = useParams<{ code: string }>();
  const code = params?.code || '';
  const { toast } = useToast();
  const { t, fmt } = useI18n();

  const [asset, setAsset] = useState<Asset | null>(null);
  const [locked, setLocked] = useState(false);
  const [password, setPassword] = useState('');
  const [errMsg, setErrMsg] = useState('');
  const [showQR, setShowQR] = useState(false);
  // 图片实际展示地址：无密码时直接用直链；有密码时用带 X-Share-Password
  // 请求头的 fetch 取回 blob 再转 object URL，密码只留在内存，绝不拼进 URL。
  const [imgSrc, setImgSrc] = useState<string | null>(null);
  const [imgErr, setImgErr] = useState('');
  const [previewTooLarge, setPreviewTooLarge] = useState(false);

  const load = async (pwd = '') => {
    if (!code) return;
    setErrMsg('');
    try {
      const res = await api.shareImage(code, pwd);
      setAsset(res.asset);
      setLocked(false);
    } catch (e: unknown) {
      const err = e as Error & { data?: { locked?: boolean } };
      if (err.data?.locked) {
        setLocked(true);
      }
      setErrMsg(err.message);
    }
  };

  useEffect(() => {
    load();
  }, [code]);

  useEffect(() => {
    if (!asset) return;
    setImgErr('');
    setPreviewTooLarge(false);
    if (!password) {
      setImgSrc(asset.direct_url);
      return;
    }
    // 超过上限的不做整文件缓冲：不拉 blob、不生成 object URL，
    // 改由用户点流式下载落盘（见 downloadOriginal）。
    // size_bytes 未知（0/缺失）时回退到旧的 blob 路径。
    if ((asset.size_bytes || 0) > PREVIEW_BLOB_LIMIT) {
      setPreviewTooLarge(true);
      setImgSrc(null);
      return;
    }
    let cancelled = false;
    let objectUrl: string | null = null;
    fetch(asset.direct_url, { headers: { 'X-Share-Password': password } })
      .then(async (res) => {
        if (!res.ok) throw new Error(t('imagePage.imageLoadFailedStatus', { status: res.status }));
        const blob = await res.blob();
        if (cancelled) return;
        objectUrl = URL.createObjectURL(blob);
        setImgSrc(objectUrl);
      })
      .catch(() => {
        if (!cancelled) setImgErr(t('imagePage.imageLoadFailed'));
      });
    return () => {
      cancelled = true;
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
    // 只依赖直链与密码：点赞等 setAsset 不应触发图片重新拉取
  }, [asset?.direct_url, password]);

  // 下载原图：有密码时复用上面取回的 blob（或现取一次），密码只走请求头；
  // 无密码时沿用直链下载，避免对跨域 R2 直链做 fetch 触发 CORS 失败。
  const downloadOriginal = async () => {
    if (!asset) return;
    try {
      let url: string | null = imgSrc && imgSrc.startsWith('blob:') ? imgSrc : null;
      if (password && !url) {
        // 大文件优先流式落盘，避免整文件进内存；不支持的浏览器回退 blob。
        if ((asset.size_bytes || 0) > PREVIEW_BLOB_LIMIT) {
          const result = await streamDownloadToDisk(asset.direct_url, asset.original_name, password);
          if (result === 'ok' || result === 'cancelled') return;
          toast(t('imagePage.streamUnsupported'), 'info');
        }
        const res = await fetch(asset.direct_url, { headers: { 'X-Share-Password': password } });
        if (!res.ok) throw new Error(t('imagePage.downloadFailedStatus', { status: res.status }));
        url = URL.createObjectURL(await res.blob());
        setTimeout(() => URL.revokeObjectURL(url!), 60_000);
      }
      const a = document.createElement('a');
      a.href = url ?? `${asset.direct_url}${asset.direct_url.includes('?') ? '&' : '?'}download=1`;
      a.download = asset.original_name;
      a.click();
    } catch {
      toast(t('imagePage.downloadFailed'), 'error');
    }
  };

  if (locked) {
    return (
      <div className="min-h-[calc(100dvh-var(--topbar-h)-var(--bottom-nav-h)-6rem)] flex items-center justify-center px-4 py-10">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            load(password);
          }}
          className="card w-full max-w-sm p-6 sm:p-7 space-y-4 text-xs text-center"
        >
          <div className="mx-auto w-12 h-12 rounded-2xl bg-brand-gradient shadow-glow flex items-center justify-center">
            <Lock className="w-5 h-5 text-white" />
          </div>
          <div className="text-sm font-semibold text-neutral-900 dark:text-white">{t('imagePage.passwordProtected')}</div>
          {errMsg && <div role="alert" className="badge-danger badge mx-auto">{errMsg}</div>}
          <input
            type="password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder={t('imagePage.passwordPlaceholder')}
            className="input"
          />
          <button type="submit" className="btn-primary w-full">
            {t('imagePage.unlock')}
          </button>
        </form>
      </div>
    );
  }

  if (errMsg && !asset) {
    return <div className="loading-text px-4">{errMsg}</div>;
  }

  if (!asset) {
    return <div className="loading-text">{t('imagePage.loadingImage')}</div>;
  }

  const exifEntries = asset.exif_data ? Object.entries(asset.exif_data).slice(0, 6) : [];

  return (
    <div className="page max-w-7xl space-y-4 sm:space-y-6">
      <div className="relative rounded-sheet overflow-hidden border border-black/[0.05] dark:border-white/[0.06] bg-[radial-gradient(ellipse_at_center,rgba(0,0,0,0.035),rgba(0,0,0,0.015))] dark:bg-[radial-gradient(ellipse_at_center,rgba(255,255,255,0.04),rgba(255,255,255,0.01))] flex items-center justify-center p-2 sm:p-6 lg:p-10 min-h-[40dvh]">
        {imgErr ? (
          <div className="py-24 sm:py-32 text-center text-xs text-neutral-400">{imgErr}</div>
        ) : previewTooLarge ? (
          <div className="py-20 sm:py-28 px-4 max-w-md text-center text-xs text-neutral-500 dark:text-neutral-400 space-y-4">
            <div className="leading-relaxed">{t('imagePage.previewTooLarge', { size: formatBytes(asset.size_bytes) })}</div>
            <button onClick={downloadOriginal} className="btn-primary">
              <Download className="w-3.5 h-3.5" /> {t('imagePage.streamDownload')}
            </button>
            <div className="hint">{t('imagePage.streamHint')}</div>
          </div>
        ) : imgSrc ? (
          <img
            src={imgSrc}
            alt={asset.original_name}
            className="max-w-full max-h-[min(78dvh,1400px)] object-contain rounded-xl sm:rounded-2xl shadow-float dark:shadow-float-dark"
          />
        ) : (
          <div className="py-24 sm:py-32 text-center text-xs text-neutral-400">{t('imagePage.loadingImage')}</div>
        )}
        {showQR && (
          <div className="absolute top-3 right-3 sm:top-6 sm:right-6 p-3 sm:p-4 rounded-2xl bg-white text-neutral-900 shadow-float space-y-1.5 text-center ring-1 ring-black/5">
            <img src={generateQRCodeDataURL(asset.share_url, 148)} alt={t('imagePage.qrCode')} className="w-28 h-28 sm:w-36 sm:h-36 mx-auto" />
            <div className="text-2xs font-medium">{t('imagePage.scanOnPhone')}</div>
          </div>
        )}
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-[minmax(0,1fr)_minmax(0,22rem)] gap-4 sm:gap-6 items-start text-xs">
        <section className="card card-pad space-y-4 min-w-0">
          <div className="space-y-2 min-w-0">
            <h1 className="font-semibold text-base sm:text-lg tracking-tight text-neutral-900 dark:text-white break-all">{asset.original_name}</h1>
            <div className="text-neutral-500 dark:text-neutral-400 flex flex-wrap items-center gap-x-2 gap-y-1 tabular-nums">
              {asset.username && asset.username !== '游客' && (
                <>
                  <Link
                    href={`/u/${encodeURIComponent(asset.username)}`}
                    className="font-medium text-brand-600 dark:text-brand-300 hover:underline"
                  >
                    @{asset.username}
                  </Link>
                  <span className="text-neutral-300 dark:text-neutral-600">·</span>
                </>
              )}
              <span>{asset.width} × {asset.height}</span>
              <span className="text-neutral-300 dark:text-neutral-600">·</span>
              <span>{formatBytes(asset.size_bytes)}</span>
              <span className="text-neutral-300 dark:text-neutral-600">·</span>
              <span className="flex items-center gap-1"><Eye className="w-3 h-3" /> {asset.view_count}</span>
              {asset.expires_at && (
                <span className="badge-warn badge">
                  <Clock className="w-3 h-3" /> {t('imagePage.expiresAt', { date: fmt.dateTime(asset.expires_at) })}
                </span>
              )}
            </div>
            {asset.has_password && password && (
              <div className="flex items-start gap-2 rounded-xl bg-amber-500/10 ring-1 ring-inset ring-amber-500/20 text-amber-700 dark:text-amber-300 px-3 py-2.5 leading-relaxed">
                <Clock className="w-3.5 h-3.5 mt-0.5 shrink-0" />
                <span>
                  {t('imagePage.signedLinkWarning')}
                </span>
              </div>
            )}
          </div>

          {exifEntries.length > 0 && (
            <div className="pt-4 divider space-y-2.5">
              <div className="eyebrow flex items-center gap-1.5"><Camera className="w-3.5 h-3.5" /> EXIF</div>
              <dl className="grid grid-cols-1 min-[420px]:grid-cols-2 sm:grid-cols-3 gap-2">
                {exifEntries.map(([k, v]) => (
                  <div key={k} className="well px-3 py-2 min-w-0">
                    <dt className="text-3xs uppercase tracking-wider text-neutral-400 truncate">{k}</dt>
                    <dd className="font-mono text-2xs text-neutral-800 dark:text-neutral-200 truncate" title={String(v)}>{String(v)}</dd>
                  </div>
                ))}
              </dl>
            </div>
          )}
        </section>

        <aside className="card card-pad space-y-3 lg:sticky lg:top-[calc(var(--topbar-h)+env(safe-area-inset-top)+1rem)]">
          <div className="grid grid-cols-2 gap-2">
            <button
              onClick={async () => {
                const ok = await copyToClipboard(asset.direct_url);
                if (!ok) {
                  toast(t('common.copyFailed'), 'error');
                } else if (asset.has_password && password) {
                  toast(t('imagePage.directCopiedSigned'), 'info');
                } else {
                  toast(t('imagePage.directCopied'), 'success');
                }
              }}
              className="btn-primary col-span-2"
            >
              <Copy className="w-3.5 h-3.5" /> {t('imagePage.copyDirect')}
            </button>
            <button onClick={downloadOriginal} className="btn-secondary">
              <Download className="w-3.5 h-3.5" /> {t('imagePage.downloadOriginal')}
            </button>
            <button onClick={() => setShowQR((v) => !v)} className={`btn-secondary ${showQR ? 'chip-active' : ''}`}>
              <QrCode className="w-3.5 h-3.5" /> {t('imagePage.qrCode')}
            </button>
          </div>
          <div className="space-y-1.5">
            <div className="eyebrow">{t('imagePage.copyAs')}</div>
            <div className="grid grid-cols-3 gap-2">
              <button
                onClick={async () => {
                  const ok = await copyToClipboard(`![${asset.original_name}](${asset.direct_url})`);
                  toast(ok ? t('imagePage.formatCopied', { format: 'Markdown' }) : t('common.copyFailed'), ok ? 'success' : 'error');
                }}
                className="btn-secondary btn-sm px-2"
              >
                Markdown
              </button>
              <button
                onClick={async () => {
                  const ok = await copyToClipboard(`<img src="${asset.direct_url}" alt="${asset.original_name}" />`);
                  toast(ok ? t('imagePage.formatCopied', { format: 'HTML' }) : t('common.copyFailed'), ok ? 'success' : 'error');
                }}
                className="btn-secondary btn-sm px-2"
              >
                HTML
              </button>
              <button
                onClick={async () => {
                  const ok = await copyToClipboard(`[img]${asset.direct_url}[/img]`);
                  toast(ok ? t('imagePage.formatCopied', { format: 'BBCode' }) : t('common.copyFailed'), ok ? 'success' : 'error');
                }}
                className="btn-secondary btn-sm px-2"
              >
                BBCode
              </button>
            </div>
          </div>
          <button
            onClick={async () => {
              try {
                const r = await api.likeShareImage(asset.short_code);
                setAsset({ ...asset, like_count: r.like_count });
                toast(t('imagePage.thanksForLike'));
              } catch {}
            }}
            className="btn-danger w-full"
          >
            <Heart className="w-3.5 h-3.5" /> {asset.like_count || 0}
          </button>
        </aside>
      </div>
    </div>
  );
}
