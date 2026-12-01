'use client';

import React, { useEffect, useState } from 'react';
import * as Dialog from '@radix-ui/react-dialog';
import { motion, AnimatePresence } from 'motion/react';
import {
  X, Copy, Check, ChevronLeft, ChevronRight, ArrowRightLeft,
  Trash2, Eye, HardDrive, ExternalLink, PanelRightClose, PanelRightOpen,
  Camera, QrCode, Sliders, KeyRound, Download, Save, Sparkles, Search, Star, RefreshCw
} from 'lucide-react';
import type { Album, Asset } from '@/types';
import { api, copyToClipboard, formatBytes } from '@/lib/api';
import { loadCustomTemplates, renderLinkTemplate, type CustomLinkTemplate } from '@/lib/templates';
import { generateQRCodeDataURL } from '@/lib/qrcode';
import { useToast } from '@/context/ToastContext';
import { useStorageEngines, storageEngineLabel } from '@/hooks/useStorageEngines';
import { useI18n } from '@/i18n';

interface LightboxProps {
  asset: Asset | null;
  assets?: Asset[];
  onClose: () => void;
  onSelect?: (asset: Asset) => void;
  onUpdated?: () => void;
  canManage?: boolean;
}

export const Lightbox: React.FC<LightboxProps> = ({
  asset,
  assets = [],
  onClose,
  onSelect,
  onUpdated,
  canManage = false,
}) => {
  const { toast } = useToast();
  const { t, fmt } = useI18n();
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [customTemplates, setCustomTemplates] = useState<CustomLinkTemplate[]>([]);

  useEffect(() => {
    if (asset) setCustomTemplates(loadCustomTemplates());
  }, [asset]);
  const [migrating, setMigrating] = useState(false);
  const [migrationTarget, setMigrationTarget] = useState('');
  const { engines: storageEngines, error: storageError } = useStorageEngines(Boolean(asset) && canManage);
  const [drawerOpen, setDrawerOpen] = useState(() => (typeof window !== 'undefined' ? window.innerWidth >= 1024 : true));
  const [showQR, setShowQR] = useState(false);
  const [zoomed, setZoomed] = useState(false);
  const [fullLoaded, setFullLoaded] = useState(false);
  const touchStartX = React.useRef<number | null>(null);

  // Full metadata edit state
  const [nameInput, setNameInput] = useState('');
  const [aliasInput, setAliasInput] = useState('');
  const [tagsInput, setTagsInput] = useState('');
  const [visInput, setVisInput] = useState<'public' | 'unlisted' | 'private' | 'password'>('public');
  const [pwdInput, setPwdInput] = useState('');
  const [albumInput, setAlbumInput] = useState('');
  // 'keep' leaves the current expiry untouched; '0' clears it; other values are hours from now.
  const [expireInput, setExpireInput] = useState('keep');
  const [albums, setAlbums] = useState<Album[]>([]);
  const [albumsLoaded, setAlbumsLoaded] = useState(false);
  const [savingMeta, setSavingMeta] = useState(false);

  // Dynamic transform builder state
  const [showTransform, setShowTransform] = useState(false);
  const [tfW, setTfW] = useState(1200);
  const [tfH, setTfH] = useState(0);
  const [tfQ, setTfQ] = useState(85);
  const [tfFmt, setTfFmt] = useState<'webp' | 'avif' | 'jpg' | 'png'>('webp');
  const [tfBlur, setTfBlur] = useState(0);
  const [tfUrl, setTfUrl] = useState('');

  // Signed expiring link state
  const [signedUrl, setSignedUrl] = useState('');
  const [signedTTL, setSignedTTL] = useState(60);
  const [aiBusy, setAiBusy] = useState(false);
  const [aiCaption, setAiCaption] = useState('');
  const [similarAssets, setSimilarAssets] = useState<Asset[]>([]);

  const idx = asset ? assets.findIndex((a) => a.id === asset.id) : -1;

  useEffect(() => {
    if (asset) {
      setNameInput(asset.original_name);
      setAliasInput(asset.short_code);
      setTagsInput((asset.tags || []).join(', '));
      setVisInput(asset.visibility);
      setPwdInput('');
      setAlbumInput(asset.album_id ? String(asset.album_id) : '');
      setExpireInput('keep');
      setTfUrl('');
      setSignedUrl('');
      setShowQR(false);
      setZoomed(false);
      setFullLoaded(false);
      setAiCaption(asset.ai_caption || '');
      setSimilarAssets([]);
      setMigrationTarget('');
    }
  }, [asset]);

  // The album picker needs the caller's albums; fetch them once per mount.
  useEffect(() => {
    if (!asset || !canManage || albumsLoaded) return;
    setAlbumsLoaded(true);
    api
      .listAlbums()
      .then((r) => setAlbums(r.albums || []))
      .catch(() => setAlbums([]));
  }, [asset, canManage, albumsLoaded]);

  // Preload adjacent images for instant arrow-key switching
  useEffect(() => {
    if (idx < 0) return;
    [assets[idx - 1], assets[idx + 1]].forEach((neighbor) => {
      if (neighbor?.direct_url) {
        const pre = new Image();
        pre.src = neighbor.direct_url;
      }
    });
  }, [idx, assets]);

  useEffect(() => {
    if (!asset) return;
    const onKey = (e: KeyboardEvent) => {
      if ((e.target as HTMLElement)?.tagName === 'INPUT' || (e.target as HTMLElement)?.tagName === 'SELECT') return;
      if (e.key === 'ArrowLeft' && idx > 0 && onSelect) onSelect(assets[idx - 1]);
      if (e.key === 'ArrowRight' && idx >= 0 && idx < assets.length - 1 && onSelect) onSelect(assets[idx + 1]);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [asset, idx, assets, onSelect]);

  const copyText = async (key: string, val: string) => {
    const ok = await copyToClipboard(val);
    if (!ok) {
      toast(t('lightbox.copyFailedManual'), 'error');
      return;
    }
    setCopiedKey(key);
    toast(t('lightbox.copiedToClipboard'));
    setTimeout(() => setCopiedKey(null), 1500);
  };

  const handleSaveMeta = async () => {
    if (!asset) return;
    setSavingMeta(true);
    try {
      const tags = tagsInput
        .split(/[,，\s]+/)
        .map((t) => t.trim())
        .filter(Boolean);
      const payload: Record<string, unknown> = {
        original_name: nameInput.trim() || asset.original_name,
        tags,
        visibility: visInput,
      };
      if (aliasInput.trim() && aliasInput.trim() !== asset.short_code) {
        payload.short_code = aliasInput.trim();
      }
      if (visInput === 'password' && pwdInput.trim()) {
        payload.password = pwdInput.trim();
      }
      const currentAlbum = asset.album_id ? String(asset.album_id) : '';
      if (albumInput !== currentAlbum) {
        if (albumInput) payload.album_id = Number(albumInput);
        else payload.clear_album = true;
      }
      if (expireInput !== 'keep') {
        payload.expire_hours = Number(expireInput);
      }
      const res = await api.updateAsset(asset.id, payload);
      onSelect?.(res.asset);
      onUpdated?.();
      toast(t('lightbox.metaSaved'));
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('common.saveFailed'), 'error');
    } finally {
      setSavingMeta(false);
    }
  };

  const handleMigrate = async () => {
    if (!asset) return;
    const target = migrationTarget;
    if (!target) return;
    setMigrating(true);
    try {
      const res = await api.migrateAsset(asset.id, target);
      toast(t('lightbox.migrated', { engine: storageEngineLabel(target) }));
      onSelect?.(res.asset);
      onUpdated?.();
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('lightbox.migrateFailed'), 'error');
    } finally {
      setMigrating(false);
    }
  };

  const handleBuildTransform = async () => {
    if (!asset) return;
    try {
      const res = await api.buildTransformUrl(asset.id, {
        width: tfW,
        height: tfH,
        quality: tfQ,
        format: tfFmt,
        blur: tfBlur,
      });
      setTfUrl(res.url);
      toast(t('lightbox.transformIssued'));
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('lightbox.generateFailed'), 'error');
    }
  };

  const handleCreateSigned = async () => {
    if (!asset) return;
    try {
      const res = await api.createSignedUrl(asset.id, signedTTL);
      setSignedUrl(res.signed_url);
      toast(t('lightbox.signedIssued'));
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('lightbox.issueFailed'), 'error');
    }
  };

  const handleTrash = async () => {
    if (!asset) return;
    try {
      await api.deleteAsset(asset.id, false);
      toast(t('lightbox.movedToTrash'));
      onClose();
      onUpdated?.();
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('common.deleteFailed'), 'error');
    }
  };

  const formats = asset
    ? [
        { key: 'direct', label: t('lightbox.formats.direct'), val: asset.direct_url },
        { key: 'webp', label: t('lightbox.formats.webp'), val: asset.webp_url },
        { key: 'avif', label: t('lightbox.formats.avif'), val: asset.avif_url },
        ...(asset.watermark_url ? [{ key: 'wm', label: t('lightbox.formats.watermark'), val: asset.watermark_url }] : []),
        { key: 'md', label: 'Markdown', val: `![${asset.original_name}](${asset.direct_url})` },
        { key: 'mdlink', label: t('lightbox.formats.markdownThumb'), val: `[![${asset.original_name}](${asset.thumb_url})](${asset.share_url})` },
        { key: 'html', label: 'HTML', val: `<img src="${asset.direct_url}" alt="${asset.original_name}" />` },
        { key: 'bb', label: 'BBCode', val: `[img]${asset.direct_url}[/img]` },
        { key: 'rst', label: 'reStructuredText', val: `.. image:: ${asset.direct_url}` },
        { key: 'css', label: 'CSS Background', val: `background-image: url("${asset.direct_url}");` },
        { key: 'share', label: t('lightbox.formats.share'), val: asset.share_url },
      ]
    : [];

  // Floating glass controls over the dark stage (≥40px tap targets).
  const glassBtn =
    'pointer-events-auto inline-flex items-center justify-center gap-1.5 h-10 w-10 sm:w-auto sm:px-3.5 rounded-full bg-[#141418]/75 hover:bg-[#1F1F26] backdrop-blur-md border border-white/[0.09] text-xs font-medium text-neutral-200 hover:text-white shadow-[0_6px_20px_-8px_rgba(0,0,0,0.6)] transition-colors shrink-0';
  const glassActive = '!bg-brand-500/25 !border-brand-400/40 !text-white';
  const navBtn =
    'hidden sm:flex z-10 absolute top-1/2 -translate-y-1/2 w-11 h-11 items-center justify-center rounded-full bg-[#141418]/70 hover:bg-[#1F1F26] backdrop-blur-md border border-white/[0.09] text-white transition-colors';
  const panelHead = 'text-2xs font-medium text-neutral-400 flex items-center gap-1.5';
  const outputLink =
    'w-full min-h-[2.25rem] flex items-center justify-between gap-2 px-3 py-1.5 rounded-lg bg-black/40 border border-white/[0.06] hover:border-white/[0.14] text-left transition-colors';

  const exifEntries = asset?.exif_data ? Object.entries(asset.exif_data).slice(0, 6) : [];
  const glowColor = asset?.dominant_color || '#3f3f46';

  return (
    <Dialog.Root open={!!asset} onOpenChange={(v) => !v && onClose()}>
      <AnimatePresence>
        {asset && (
          <Dialog.Portal forceMount>
            <Dialog.Overlay asChild>
              <motion.div
                initial={{ opacity: 0 }}
                animate={{ opacity: 1 }}
                exit={{ opacity: 0 }}
                className="fixed inset-0 z-[95] bg-[#08080A]/95 backdrop-blur-sm"
              />
            </Dialog.Overlay>
            <Dialog.Content asChild>
              <div className="dark fixed inset-0 z-[96] h-[100dvh] flex flex-col lg:flex-row overflow-hidden px-safe text-neutral-100 outline-none">
                <Dialog.Title className="sr-only">{asset.original_name}</Dialog.Title>

                {/* Left: Canvas Stage */}
                <div
                  className="relative flex-1 min-h-0 min-w-0 flex items-center justify-center px-3 sm:px-20 pt-[calc(env(safe-area-inset-top)+4.25rem)] pb-[max(1rem,env(safe-area-inset-bottom))] sm:pb-10 select-none overflow-hidden"
                  onTouchStart={(e) => {
                    touchStartX.current = e.touches[0]?.clientX ?? null;
                  }}
                  onTouchEnd={(e) => {
                    if (touchStartX.current === null || !onSelect) return;
                    const endX = e.changedTouches[0]?.clientX ?? touchStartX.current;
                    const dx = endX - touchStartX.current;
                    touchStartX.current = null;
                    if (Math.abs(dx) > 56) {
                      if (dx > 0 && idx > 0) onSelect(assets[idx - 1]);
                      if (dx < 0 && idx >= 0 && idx < assets.length - 1) onSelect(assets[idx + 1]);
                    }
                  }}
                >
                  <div
                    className="pointer-events-none absolute inset-0 transition-all duration-700"
                    style={{
                      background: `radial-gradient(circle at center, ${glowColor}38 0%, ${glowColor}12 38%, transparent 72%)`,
                    }}
                  />

                  <div className="absolute top-[max(0.75rem,calc(env(safe-area-inset-top)+0.5rem))] left-3 sm:left-5 right-3 sm:right-5 flex items-center justify-between gap-2 z-10 pointer-events-none">
                    <button
                      onClick={onClose}
                      aria-label={t('common.close')}
                      className={`${glassBtn} sm:!w-10 sm:!px-0`}
                    >
                      <X className="w-4 h-4" />
                    </button>

                    <div className="flex items-center gap-1.5 sm:gap-2 pointer-events-auto min-w-0">
                      {canManage && (
                        <button
                          onClick={async () => {
                            try {
                              const r = await api.toggleFavorite(asset.id);
                              onSelect?.({ ...asset, is_favorite: r.is_favorite });
                              onUpdated?.();
                              toast(r.is_favorite ? t('lightbox.favorited') : t('lightbox.unfavorited'));
                            } catch {}
                          }}
                          className={`${glassBtn} ${asset.is_favorite ? '!text-amber-300 !border-amber-400/30' : ''}`}
                          title={t('lightbox.favoriteTitle')}
                        >
                          <Star className={`w-3.5 h-3.5 ${asset.is_favorite ? 'fill-amber-400' : ''}`} />
                          <span className="hidden sm:inline">{asset.is_favorite ? t('lightbox.favoritedLabel') : t('lightbox.favoriteLabel')}</span>
                        </button>
                      )}
                      {canManage && (
                        <label className={`${glassBtn} cursor-pointer`} title={t('lightbox.replaceTitle')}>
                          <RefreshCw className="w-3.5 h-3.5" />
                          <span className="hidden sm:inline">{t('lightbox.replace')}</span>
                          <input
                            type="file"
                            accept="image/*"
                            className="hidden"
                            onChange={async (e) => {
                              const f = e.target.files?.[0];
                              if (!f) return;
                              try {
                                const r = await api.replaceAsset(asset.id, f);
                                onSelect?.(r.asset);
                                onUpdated?.();
                                toast(t('lightbox.replaced'));
                              } catch (err: unknown) {
                                toast(err instanceof Error ? err.message : t('lightbox.replaceFailed'), 'error');
                              }
                              e.target.value = '';
                            }}
                          />
                        </label>
                      )}
                      <a
                        href={`${asset.direct_url}${asset.direct_url.includes('?') ? '&' : '?'}download=1`}
                        download={asset.original_name}
                        title={t('lightbox.downloadOriginal')}
                        className={glassBtn}
                      >
                        <Download className="w-3.5 h-3.5" />
                        <span className="hidden sm:inline">{t('lightbox.downloadOriginal')}</span>
                      </a>
                      <button
                        onClick={() => setShowQR((v) => !v)}
                        title={t('lightbox.qrCode')}
                        className={`${glassBtn} ${showQR ? glassActive : ''}`}
                      >
                        <QrCode className="w-3.5 h-3.5" />
                        <span className="hidden sm:inline">{t('lightbox.qrCode')}</span>
                      </button>
                      <button
                        onClick={() => setDrawerOpen((v) => !v)}
                        title={drawerOpen ? t('lightbox.hideInfo') : t('lightbox.showInfo')}
                        className={`${glassBtn} ${drawerOpen ? glassActive : ''}`}
                      >
                        {drawerOpen ? <PanelRightClose className="w-3.5 h-3.5" /> : <PanelRightOpen className="w-3.5 h-3.5" />}
                        <span className="hidden sm:inline">{drawerOpen ? t('lightbox.hideInfo') : t('lightbox.showInfo')}</span>
                      </button>
                    </div>
                  </div>

                  {showQR && (
                    <div className="z-20 absolute top-[calc(env(safe-area-inset-top)+4rem)] right-3 sm:right-5 p-4 rounded-card bg-white text-neutral-900 shadow-float-dark space-y-2 text-center">
                      <img src={generateQRCodeDataURL(asset.share_url, 156)} alt={t('lightbox.qrCode')} className="w-36 h-36 mx-auto" />
                      <div className="text-2xs font-medium">{t('lightbox.scanToView')}</div>
                    </div>
                  )}

                  {idx > 0 && onSelect && (
                    <button
                      onClick={() => onSelect(assets[idx - 1])}
                      aria-label={t('lightbox.previous')}
                      className={`${navBtn} left-4 sm:left-5`}
                    >
                      <ChevronLeft className="w-5 h-5" />
                    </button>
                  )}

                  {idx >= 0 && idx < assets.length - 1 && onSelect && (
                    <button
                      onClick={() => onSelect(assets[idx + 1])}
                      aria-label={t('lightbox.next')}
                      className={`${navBtn} right-4 sm:right-5`}
                    >
                      <ChevronRight className="w-5 h-5" />
                    </button>
                  )}

                  <div
                    onClick={() => setZoomed((z) => !z)}
                    className={`relative z-[1] w-full h-full flex items-center justify-center ${zoomed ? 'cursor-zoom-out' : 'cursor-zoom-in'}`}
                    title={t('lightbox.zoomToggle')}
                  >
                    {!fullLoaded && asset.thumb_url && (
                      <img
                        src={asset.thumb_url}
                        alt={asset.original_name}
                        className="max-h-full max-w-full object-contain rounded-xl shadow-[0_30px_80px_-20px_rgba(0,0,0,0.8)] blur-[1px]"
                      />
                    )}
                    <img
                      key={`${asset.id}-${asset.sha256}`}
                      src={`${asset.direct_url}${asset.direct_url.includes('?') ? '&' : '?'}v=${asset.sha256.slice(0, 8)}`}
                      alt={asset.original_name}
                      decoding="async"
                      onLoad={() => setFullLoaded(true)}
                      className={`${fullLoaded ? 'relative opacity-100' : 'absolute opacity-0'} max-h-full max-w-full object-contain rounded-xl shadow-[0_30px_80px_-20px_rgba(0,0,0,0.8)] transition-transform duration-200 ${
                        zoomed ? 'scale-150' : 'scale-100'
                      }`}
                    />
                  </div>
                </div>

                {/* Right: Collapsible Precision Inspector Drawer */}
                <AnimatePresence initial={false}>
                  {drawerOpen && (
                    <motion.aside
                      initial={{ opacity: 0, y: 16 }}
                      animate={{ opacity: 1, y: 0 }}
                      exit={{ opacity: 0, y: 16 }}
                      transition={{ duration: 0.18 }}
                      className="w-full lg:w-[380px] xl:w-[420px] shrink-0 bg-[#121216]/95 backdrop-blur-xl border-t lg:border-t-0 lg:border-l border-white/[0.08] rounded-t-sheet lg:rounded-none shadow-float-dark text-neutral-100 px-4 sm:px-5 pt-4 sm:pt-5 lg:pt-[max(1.25rem,calc(env(safe-area-inset-top)+0.75rem))] pb-[max(1.25rem,calc(env(safe-area-inset-bottom)+0.75rem))] overflow-y-auto overscroll-contain flex flex-col gap-4 max-h-[56dvh] lg:max-h-none lg:h-full"
                    >
                      <div>
                        <div className="flex items-start justify-between gap-2">
                          <h3 className="font-semibold text-sm tracking-tight truncate pt-2" title={asset.original_name}>
                            {asset.original_name}
                          </h3>
                          <a
                            href={asset.share_url}
                            target="_blank"
                            rel="noreferrer"
                            className="btn-icon -mr-1.5"
                            title={t('lightbox.openSharePage')}
                          >
                            <ExternalLink className="w-3.5 h-3.5" />
                          </a>
                        </div>
                        <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-2xs font-mono text-neutral-400 tabular-nums">
                          <span>{asset.width} × {asset.height}</span>
                          <span>·</span>
                          <span>{formatBytes(asset.size_bytes)}</span>
                          <span>·</span>
                          <span className="flex items-center gap-1"><Eye className="w-3 h-3" /> {asset.view_count}</span>
                        </div>
                      </div>

                      {/* 5-Color Palette */}
                      {asset.color_palette?.length > 0 && (
                        <div className="space-y-1.5">
                          <div className="eyebrow">{t('lightbox.palette')}</div>
                          <div className="flex items-center gap-2">
                            {asset.color_palette.map((c, i) => (
                              <button
                                key={i}
                                onClick={() => copyText(`color-${i}`, c)}
                                className="w-8 h-8 rounded-full border border-white/15 ring-offset-2 ring-offset-[#121216] hover:ring-2 hover:ring-white/40 transition-shadow"
                                style={{ backgroundColor: c }}
                                title={t('lightbox.copyColor', { color: c })}
                              />
                            ))}
                          </div>
                        </div>
                      )}

                      {/* EXIF Parameters */}
                      {exifEntries.length > 0 && (
                        <div className="well p-3.5 space-y-2.5">
                          <div className={panelHead}>
                            <Camera className="w-3.5 h-3.5" /> {t('lightbox.exif')}
                          </div>
                          <div className="grid grid-cols-2 gap-2 text-2xs">
                            {exifEntries.map(([k, v]) => (
                              <div key={k} className="truncate">
                                <span className="text-neutral-500 block">{k}</span>
                                <span className="font-mono tabular-nums text-neutral-200">{String(v)}</span>
                              </div>
                            ))}
                          </div>
                        </div>
                      )}

                      {/* AI Vision Auto-Tagging & Similar Search */}
                      {canManage && (
                        <div className="well p-3.5 space-y-3 text-xs">
                          <div className="flex items-center gap-2">
                            <button
                              disabled={aiBusy}
                              onClick={async () => {
                                setAiBusy(true);
                                try {
                                  const res = await api.aiAnalyzeAsset(asset.id);
                                  setAiCaption(res.caption || '');
                                  if (res.asset) {
                                    onSelect?.(res.asset);
                                    setTagsInput((res.asset.tags || []).join(', '));
                                  }
                                  onUpdated?.();
                                  toast(res.provider === 'vision-llm' ? t('lightbox.aiDoneVision') : t('lightbox.aiDoneBasic'));
                                } catch (e: unknown) {
                                  toast(e instanceof Error ? e.message : t('lightbox.aiFailed'), 'error');
                                } finally {
                                  setAiBusy(false);
                                }
                              }}
                              className="btn-secondary btn-sm flex-1"
                            >
                              <Sparkles className="w-3.5 h-3.5 text-brand-warm" />
                              <span>{aiBusy ? t('lightbox.aiBusy') : t('lightbox.aiTag')}</span>
                            </button>
                            <button
                              onClick={async () => {
                                try {
                                  const res = await api.findSimilarAssets(asset.id);
                                  setSimilarAssets(res.similar || []);
                                  if (!res.similar?.length) toast(t('lightbox.noSimilar'));
                                } catch (e: unknown) {
                                  toast(e instanceof Error ? e.message : t('lightbox.searchFailed'), 'error');
                                }
                              }}
                              className="btn-secondary btn-sm"
                            >
                              <Search className="w-3.5 h-3.5" /> {t('lightbox.findSimilar')}
                            </button>
                          </div>
                          {aiCaption && (
                            <div className="text-2xs text-neutral-300 bg-black/30 rounded-lg p-2.5 leading-relaxed">
                              {aiCaption}
                            </div>
                          )}
                          {similarAssets.length > 0 && (
                            <div className="space-y-1.5 pt-1">
                              <div className="eyebrow">{t('lightbox.similarImages')}</div>
                              <div className="grid grid-cols-4 gap-1.5">
                                {similarAssets.slice(0, 8).map((sim) => (
                                  <button
                                    key={sim.id}
                                    onClick={() => onSelect?.(sim)}
                                    className="aspect-square rounded-lg overflow-hidden border border-white/10 hover:border-brand-400/70 transition-colors"
                                  >
                                    <img src={sim.thumb_url || sim.direct_url} alt={sim.original_name} className="w-full h-full object-cover" />
                                  </button>
                                ))}
                              </div>
                            </div>
                          )}
                        </div>
                      )}

                      {/* Full Metadata Editor */}
                      {canManage && (
                        <div className="well p-3.5 space-y-3 text-xs">
                          <div className={panelHead}>{t('lightbox.editTitle')}</div>
                          <input
                            value={nameInput}
                            onChange={(e) => setNameInput(e.target.value)}
                            placeholder={t('lightbox.namePlaceholder')}
                            className="input input-sm"
                          />
                          <div className="grid grid-cols-2 gap-2">
                            <input
                              value={aliasInput}
                              onChange={(e) => setAliasInput(e.target.value)}
                              placeholder={t('lightbox.aliasPlaceholder')}
                              className="input input-sm font-mono min-w-0"
                            />
                            <select
                              value={visInput}
                              onChange={(e) => setVisInput(e.target.value as 'public' | 'unlisted' | 'private' | 'password')}
                              className="select select-sm min-w-0"
                            >
                              <option value="public">{t('lightbox.visibility.public')}</option>
                              <option value="unlisted">{t('lightbox.visibility.unlisted')}</option>
                              <option value="private">{t('lightbox.visibility.private')}</option>
                              <option value="password">{t('lightbox.visibility.password')}</option>
                            </select>
                          </div>
                          {visInput === 'password' && (
                            <input
                              type="password"
                              value={pwdInput}
                              onChange={(e) => setPwdInput(e.target.value)}
                              placeholder={t('lightbox.newPasswordPlaceholder')}
                              className="input input-sm"
                            />
                          )}
                          <input
                            value={tagsInput}
                            onChange={(e) => setTagsInput(e.target.value)}
                            placeholder={t('lightbox.tagsPlaceholder')}
                            className="input input-sm"
                          />
                          <div className="grid grid-cols-2 gap-2">
                            <label className="block min-w-0">
                              <span className="label">{t('lightbox.album')}</span>
                              <select
                                value={albumInput}
                                onChange={(e) => setAlbumInput(e.target.value)}
                                className="select select-sm"
                              >
                                <option value="">{t('lightbox.noAlbum')}</option>
                                {asset.album_id && !albums.some((al) => al.id === asset.album_id) && (
                                  <option value={String(asset.album_id)}>{asset.album_title || t('lightbox.albumFallback', { id: asset.album_id })}</option>
                                )}
                                {albums.map((al) => (
                                  <option key={al.id} value={String(al.id)}>{al.title}</option>
                                ))}
                              </select>
                            </label>
                            <label className="block min-w-0">
                              <span className="label">{t('lightbox.expiry')}</span>
                              <select
                                value={expireInput}
                                onChange={(e) => setExpireInput(e.target.value)}
                                className="select select-sm"
                              >
                                <option value="keep">{asset.expires_at ? t('lightbox.keepCurrent') : t('lightbox.keepForever')}</option>
                                {asset.expires_at && <option value="0">{t('lightbox.makePermanent')}</option>}
                                <option value="1">{t('lightbox.expireIn1h')}</option>
                                <option value="24">{t('lightbox.expireIn24h')}</option>
                                <option value="168">{t('lightbox.expireIn7d')}</option>
                                <option value="720">{t('lightbox.expireIn30d')}</option>
                              </select>
                            </label>
                          </div>
                          {asset.expires_at && (
                            <div className="text-2xs text-amber-300/90 leading-relaxed">
                              {t('lightbox.expiresAt', { date: fmt.dateTime(asset.expires_at) })}
                            </div>
                          )}
                          <button
                            disabled={savingMeta}
                            onClick={handleSaveMeta}
                            className="btn-primary btn-sm w-full"
                          >
                            <Save className="w-3.5 h-3.5" /> {savingMeta ? t('common.saving') : t('lightbox.saveChanges')}
                          </button>
                        </div>
                      )}

                      {/* Temporary Signed Direct Link for Private/Password Images */}
                      {canManage && (
                        <div className="well p-3.5 space-y-2.5 text-xs">
                          <div className="flex items-center justify-between text-2xs font-medium text-neutral-400">
                            <span className="flex items-center gap-1.5"><KeyRound className="w-3.5 h-3.5" /> {t('lightbox.signedLink')}</span>
                          </div>
                          <div className="flex gap-1.5">
                            <select
                              value={signedTTL}
                              onChange={(e) => setSignedTTL(Number(e.target.value))}
                              className="select select-sm !w-auto shrink-0"
                            >
                              <option value={15}>{t('lightbox.ttl15m')}</option>
                              <option value={60}>{t('lightbox.ttl1h')}</option>
                              <option value={1440}>{t('lightbox.ttl24h')}</option>
                              <option value={10080}>{t('lightbox.ttl7d')}</option>
                            </select>
                            <button
                              onClick={handleCreateSigned}
                              className="btn-secondary btn-sm flex-1"
                            >
                              {t('lightbox.issueSigned')}
                            </button>
                          </div>
                          {signedUrl && (
                            <button
                              onClick={() => copyText('signed', signedUrl)}
                              className={outputLink}
                            >
                              <span className="font-mono text-2xs text-emerald-400 truncate">{signedUrl}</span>
                              <Copy className="w-3.5 h-3.5 shrink-0 text-neutral-400" />
                            </button>
                          )}
                        </div>
                      )}

                      {/* Custom Link Copy Templates */}
                      {customTemplates.length > 0 && (
                        <div className="well p-3.5 space-y-2.5 text-xs">
                          <div className={panelHead}>{t('lightbox.customTemplates')}</div>
                          <div className="flex flex-wrap gap-1.5">
                            {customTemplates.map((tpl) => (
                              <button
                                key={tpl.id}
                                onClick={() => copyText(`tpl-${tpl.id}`, renderLinkTemplate(tpl.template, asset))}
                                className="chip min-h-[2rem] text-2xs"
                              >
                                {copiedKey === `tpl-${tpl.id}` ? <Check className="w-3 h-3 text-emerald-400" /> : <Copy className="w-3 h-3" />}
                                <span>{tpl.name}</span>
                              </button>
                            ))}
                          </div>
                        </div>
                      )}

                      {/* Dynamic Image Transform Builder */}
                      <div className="well p-3.5 space-y-3 text-xs">
                        <button
                          onClick={() => setShowTransform((v) => !v)}
                          className="w-full min-h-[2rem] flex items-center justify-between text-2xs font-medium text-neutral-300 hover:text-white transition-colors"
                        >
                          <span className="flex items-center gap-1.5"><Sliders className="w-3.5 h-3.5" /> {t('lightbox.transformTitle')}</span>
                          <span className="text-brand-300">{showTransform ? t('lightbox.collapse') : t('lightbox.expand')}</span>
                        </button>
                        {showTransform && (
                          <div className="space-y-2.5 pt-1">
                            <div className="grid grid-cols-2 gap-2">
                              <div>
                                <label className="label">{t('lightbox.width')}</label>
                                <input type="number" value={tfW} onChange={(e) => setTfW(Number(e.target.value))} className="input input-sm font-mono" />
                              </div>
                              <div>
                                <label className="label">{t('lightbox.height')}</label>
                                <input type="number" value={tfH} onChange={(e) => setTfH(Number(e.target.value))} className="input input-sm font-mono" />
                              </div>
                              <div>
                                <label className="label">{t('lightbox.outputFormat')}</label>
                                <select value={tfFmt} onChange={(e) => setTfFmt(e.target.value as 'webp' | 'avif' | 'jpg' | 'png')} className="select select-sm">
                                  <option value="webp">WebP</option>
                                  <option value="avif">AVIF</option>
                                  <option value="jpg">JPEG</option>
                                  <option value="png">PNG</option>
                                </select>
                              </div>
                              <div>
                                <label className="label">{t('lightbox.qualityBlur', { quality: tfQ, blur: tfBlur })}</label>
                                <div className="flex gap-1.5">
                                  <input type="number" min={10} max={100} value={tfQ} onChange={(e) => setTfQ(Number(e.target.value))} className="input input-sm font-mono !w-1/2 min-w-0" />
                                  <input type="number" min={0} max={50} value={tfBlur} onChange={(e) => setTfBlur(Number(e.target.value))} className="input input-sm font-mono !w-1/2 min-w-0" />
                                </div>
                              </div>
                            </div>
                            <button onClick={handleBuildTransform} className="btn-secondary btn-sm w-full">
                              {t('lightbox.buildTransform')}
                            </button>
                            {tfUrl && (
                              <button onClick={() => copyText('tf', tfUrl)} className={outputLink}>
                                <span className="font-mono text-2xs text-sky-400 truncate">{tfUrl}</span>
                                <Copy className="w-3.5 h-3.5 shrink-0 text-neutral-400" />
                              </button>
                            )}
                          </div>
                        )}
                      </div>

                      {/* Storage Engine */}
                      <div className="well p-3.5 space-y-2.5">
                        <div className="flex items-center justify-between text-xs">
                          <span className={panelHead}>
                            <HardDrive className="w-3.5 h-3.5" /> {t('lightbox.storageEngine')}
                          </span>
                          <span className="badge badge-brand font-mono">
                            {storageEngineLabel(asset.storage_engine)}
                          </span>
                        </div>
                        <div className="text-2xs font-mono tabular-nums text-neutral-500 truncate" title={asset.sha256}>
                          SHA256: {asset.sha256.slice(0, 16)}...
                        </div>
                        {canManage && (
                          <div className="space-y-2">
                          <label htmlFor="asset-migration-target" className="label !mb-0">{t('lightbox.migrationTarget')}</label>
                          <select id="asset-migration-target" value={migrationTarget} onChange={(e) => setMigrationTarget(e.target.value)} className="select select-sm" disabled={migrating}>
                            <option value="">{t('lightbox.selectTarget')}</option>
                            {storageEngines.filter((e) => e.name !== asset.storage_engine).map((e) => <option key={e.name} value={e.name}>{e.label}</option>)}
                          </select>
                          {storageError && <p role="alert" className="text-red-400 text-xs">{storageError}</p>}
                          <button
                            disabled={migrating || !migrationTarget}
                            onClick={handleMigrate}
                            className="btn-secondary btn-sm w-full"
                          >
                            <ArrowRightLeft className="w-3.5 h-3.5" />
                            <span>{migrating ? t('lightbox.migrating') : t('lightbox.migrate')}</span>
                          </button>
                          </div>
                        )}
                      </div>

                      {/* Quick Copy Links */}
                      <div className="space-y-1.5">
                        <div className="eyebrow">{t('lightbox.links')}</div>
                        <div className="space-y-1.5">
                          {formats.map((f) => (
                            <button
                              key={f.key}
                              onClick={() => copyText(f.key, f.val)}
                              className={`w-full min-h-[2.75rem] flex items-center justify-between gap-2 px-3 py-2 rounded-xl border text-left transition-colors group ${copiedKey === f.key ? 'bg-emerald-500/10 border-emerald-500/30' : 'bg-white/[0.03] hover:bg-white/[0.06] border-white/[0.06] hover:border-brand-400/40'}`}
                            >
                              <div className="min-w-0">
                                <div className="text-3xs text-neutral-400">{f.label}</div>
                                <div className="text-xs font-mono tabular-nums text-neutral-200 truncate">{f.val}</div>
                              </div>
                              {copiedKey === f.key ? (
                                <Check className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                              ) : (
                                <Copy className="w-3.5 h-3.5 text-neutral-500 group-hover:text-brand-300 shrink-0 transition-colors" />
                              )}
                            </button>
                          ))}
                        </div>
                      </div>

                      {canManage && (
                        <button
                          onClick={handleTrash}
                          className="btn-danger mt-auto w-full shrink-0"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                          <span>{t('lightbox.moveToTrash')}</span>
                        </button>
                      )}
                    </motion.aside>
                  )}
                </AnimatePresence>
              </div>
            </Dialog.Content>
          </Dialog.Portal>
        )}
      </AnimatePresence>
    </Dialog.Root>
  );
};
