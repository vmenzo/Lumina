'use client';

import React, { useEffect, useState } from 'react';
import { useParams } from 'next/navigation';
import { Lock, Share2, QrCode, Copy, X } from 'lucide-react';
import { api, copyToClipboard, formatAssetLinksBatch } from '@/lib/api';
import { generateQRCodeDataURL } from '@/lib/qrcode';
import { useToast } from '@/context/ToastContext';
import type { Album, Asset } from '@/types';
import { JustifiedGrid } from '@/components/JustifiedGrid';
import { Lightbox } from '@/components/Lightbox';
import { useT } from '@/i18n';

export default function ShareAlbumPage() {
  const params = useParams<{ slug: string }>();
  const slug = params?.slug || '';
  const { toast } = useToast();
  const t = useT();

  const [album, setAlbum] = useState<Album | null>(null);
  const [assets, setAssets] = useState<Asset[]>([]);
  const [locked, setLocked] = useState(false);
  const [password, setPassword] = useState('');
  const [errMsg, setErrMsg] = useState('');
  const [active, setActive] = useState<Asset | null>(null);
  const [showQR, setShowQR] = useState(false);

  const load = async (pwd = '') => {
    if (!slug) return;
    setErrMsg('');
    try {
      const res = await api.shareAlbum(slug, pwd);
      setAlbum(res.album);
      setAssets(res.assets || []);
      setLocked(false);
    } catch (e: unknown) {
      const err = e as Error & { data?: { locked?: boolean } };
      if (err.data?.locked) setLocked(true);
      setErrMsg(err.message);
    }
  };

  useEffect(() => {
    load();
  }, [slug]);

  const shareUrl = typeof window !== 'undefined' ? window.location.href : '';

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
          <div className="text-sm font-semibold text-neutral-900 dark:text-white">{t('albumPage.locked')}</div>
          {errMsg && <div role="alert" className="badge-danger badge mx-auto">{errMsg}</div>}
          <input
            type="password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder={t('albumPage.passwordPlaceholder')}
            className="input"
          />
          <button type="submit" className="btn-primary w-full">
            {t('albumPage.unlock')}
          </button>
        </form>
      </div>
    );
  }

  if (errMsg && !album) {
    return <div className="loading-text px-4">{errMsg}</div>;
  }

  if (!album) {
    return <div className="loading-text">{t('albumPage.loading')}</div>;
  }

  return (
    <div className="page page-wide">
      <header className="card card-pad sm:p-6 flex flex-col md:flex-row md:items-end justify-between gap-4 sm:gap-5">
        <div className="min-w-0 space-y-1.5">
          <div className="eyebrow">{t('albumPage.eyebrow')}</div>
          <h1 className="page-title break-words">{album.title}</h1>
          <p className="page-subtitle mt-0">
            {album.description ? `${album.description} · ` : ''}{t('albumPage.count', { count: assets.length })}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2 shrink-0">
          <button
            onClick={async () => {
              const ok = await copyToClipboard(shareUrl);
              toast(ok ? t('albumPage.linkCopied') : t('common.copyFailed'), ok ? 'success' : 'error');
            }}
            className="btn-primary flex-1 sm:flex-none"
          >
            <Share2 className="w-3.5 h-3.5" /> {t('albumPage.copyShareLink')}
          </button>
          <button onClick={() => setShowQR(true)} className="btn-secondary">
            <QrCode className="w-3.5 h-3.5" /> {t('albumPage.qrCode')}
          </button>
          {assets.length > 0 && (
            <button
              onClick={async () => {
                const ok = await copyToClipboard(formatAssetLinksBatch(assets, 'markdown'));
                toast(ok ? t('albumPage.markdownCopied', { count: assets.length }) : t('common.copyFailed'), ok ? 'success' : 'error');
              }}
              className="btn-secondary"
            >
              <Copy className="w-3.5 h-3.5" /> {t('albumPage.copyAllMarkdown')}
            </button>
          )}
        </div>
      </header>

      <JustifiedGrid assets={assets} gap={8} onOpenLightbox={setActive} />

      <Lightbox asset={active} assets={assets} onClose={() => setActive(null)} onSelect={setActive} />

      {showQR && shareUrl && (
        <div className="fixed inset-0 z-50">
          <div className="overlay" onClick={() => setShowQR(false)} />
          <div className="dialog-wrap pointer-events-none">
            <div role="dialog" aria-modal="true" aria-label={t('albumPage.qrAria')} className="dialog sm:max-w-xs text-center space-y-4 pointer-events-auto" onClick={(e) => e.stopPropagation()}>
              <div className="sheet-handle" />
              <div className="flex items-center justify-between gap-2">
                <span className="text-sm font-semibold truncate text-neutral-900 dark:text-white">{album.title}</span>
                <button onClick={() => setShowQR(false)} className="btn-icon -mr-2" aria-label={t('common.close')}>
                  <X className="w-4 h-4" />
                </button>
              </div>
              <div className="mx-auto w-fit p-1 rounded-[1.25rem] bg-brand-gradient">
                <img src={generateQRCodeDataURL(shareUrl, 200)} alt={t('albumPage.qrAria')} className="w-48 h-48 rounded-2xl bg-white p-2.5" />
              </div>
              <p className="text-2xs text-neutral-400">{t('albumPage.qrHint')}</p>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
