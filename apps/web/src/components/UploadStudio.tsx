'use client';

import React, { useEffect, useRef, useState } from 'react';
import * as Dialog from '@radix-ui/react-dialog';
import * as Tabs from '@radix-ui/react-tabs';
import * as Switch from '@radix-ui/react-switch';
import { motion, AnimatePresence } from 'motion/react';
import {
  X, UploadCloud, Link2, CheckCircle2, Zap, Copy, ClipboardPaste,
  RotateCw, FlipHorizontal, Crop, SlidersHorizontal, Check
} from 'lucide-react';
import { api, copyToClipboard, directUploadFile, formatAssetLinksBatch, type BatchLinkFormat } from '@/lib/api';
import type { Album, Asset, WatermarkPreset } from '@/types';
import { useAuth } from '@/context/AuthContext';
import { useToast } from '@/context/ToastContext';
import { useStorageEngines } from '@/hooks/useStorageEngines';
import { useT } from '@/i18n';

interface UploadStudioProps {
  open: boolean;
  initialFiles?: File[];
  /** Pre-fills the remote-fetch tab (e.g. a link shared into the PWA). */
  initialRemoteUrl?: string;
  onClose: () => void;
  onUploaded: () => void;
}

interface QueueItem {
  id: string;
  file: File;
  pct: number;
  stage: string;
  done: boolean;
  instant?: boolean;
  error?: string;
  asset?: Asset;
  skippedTransforms?: string[];
}

async function transformImageFile(
  file: File,
  rotateDeg: number,
  flipH: boolean,
  aspectRatio: 'free' | '1:1' | '16:9' | '4:3'
): Promise<File> {
  const bmp = await createImageBitmap(file);
  const swap = rotateDeg % 180 !== 0;
  const rotW = swap ? bmp.height : bmp.width;
  const rotH = swap ? bmp.width : bmp.height;

  // Step 1: draw rotated & flipped onto temp canvas
  const tmp = document.createElement('canvas');
  tmp.width = rotW;
  tmp.height = rotH;
  const tctx = tmp.getContext('2d');
  if (!tctx) return file;
  tctx.translate(rotW / 2, rotH / 2);
  tctx.rotate((rotateDeg * Math.PI) / 180);
  if (flipH) tctx.scale(-1, 1);
  tctx.drawImage(bmp, -bmp.width / 2, -bmp.height / 2);

  // Step 2: optional center aspect crop
  let cropW = rotW;
  let cropH = rotH;
  if (aspectRatio !== 'free') {
    const ratio = aspectRatio === '1:1' ? 1 : aspectRatio === '16:9' ? 16 / 9 : 4 / 3;
    if (rotW / rotH > ratio) {
      cropW = Math.round(rotH * ratio);
    } else {
      cropH = Math.round(rotW / ratio);
    }
  }
  const out = document.createElement('canvas');
  out.width = cropW;
  out.height = cropH;
  const octx = out.getContext('2d');
  if (!octx) return file;
  octx.drawImage(tmp, (rotW - cropW) / 2, (rotH - cropH) / 2, cropW, cropH, 0, 0, cropW, cropH);

  const blob: Blob | null = await new Promise((resolve) => out.toBlob(resolve, file.type || 'image/jpeg', 0.92));
  if (!blob) return file;
  return new File([blob], file.name, { type: blob.type });
}

export const UploadStudio: React.FC<UploadStudioProps> = ({ open, initialFiles = [], initialRemoteUrl = '', onClose, onUploaded }) => {
  const { user } = useAuth();
  const { toast } = useToast();
  const t = useT();
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const editInputRef = useRef<HTMLInputElement | null>(null);

  const [tab, setTab] = useState<'file' | 'remote'>('file');
  const [albums, setAlbums] = useState<Album[]>([]);
  const [watermarkPresets, setWatermarkPresets] = useState<WatermarkPreset[]>([]);
  const [watermarkId, setWatermarkId] = useState<string>('');
  const [engine, setEngine] = useState('smart');
  const { engines: storageEngines, error: storageError } = useStorageEngines(open);
  const [albumId, setAlbumId] = useState<string>('');
  const [visibility, setVisibility] = useState<'public' | 'unlisted' | 'private' | 'password'>('public');
  const [password, setPassword] = useState('');
  const [expireHours, setExpireHours] = useState(0);
  const [customAlias, setCustomAlias] = useState('');
  const [stripGps, setStripGps] = useState(true);
  const [convertWebp, setConvertWebp] = useState(() => {
    if (typeof window === 'undefined') return false;
    try { return Boolean(JSON.parse(localStorage.getItem('lumina_upload_prefs') || '{}').convertWebp); } catch { return false; }
  });
  const [clientCompress, setClientCompress] = useState(() => {
    if (typeof window === 'undefined') return false;
    try { return Boolean(JSON.parse(localStorage.getItem('lumina_upload_prefs') || '{}').clientCompress); } catch { return false; }
  });
  const [quality, setQuality] = useState(() => {
    if (typeof window === 'undefined') return 0.85;
    try { return Number(JSON.parse(localStorage.getItem('lumina_upload_prefs') || '{}').quality) || 0.85; } catch { return 0.85; }
  });
  const [maxWidth, setMaxWidth] = useState(() => {
    if (typeof window === 'undefined') return 0;
    try { return Number(JSON.parse(localStorage.getItem('lumina_upload_prefs') || '{}').maxWidth) || 0; } catch { return 0; }
  });

  useEffect(() => {
    if (typeof window === 'undefined') return;
    try {
      localStorage.setItem('lumina_upload_prefs', JSON.stringify({ convertWebp, clientCompress, quality, maxWidth }));
    } catch {}
  }, [convertWebp, clientCompress, quality, maxWidth]);
  const [remoteUrl, setRemoteUrl] = useState('');
  const [remoteBusy, setRemoteBusy] = useState(false);
  const [queue, setQueue] = useState<QueueItem[]>([]);
  const [batchFmt, setBatchFmt] = useState<BatchLinkFormat>('markdown');
  const [copiedBatch, setCopiedBatch] = useState(false);

  // Quick Pre-Upload Image Editor State
  const [editingFile, setEditingFile] = useState<File | null>(null);
  const [editPreview, setEditPreview] = useState<string>('');
  const [rotateDeg, setRotateDeg] = useState(0);
  const [flipH, setFlipH] = useState(false);
  const [cropAspect, setCropAspect] = useState<'free' | '1:1' | '16:9' | '4:3'>('free');

  useEffect(() => {
    if (open && user) {
      api.listAlbums().then((r) => setAlbums(r.albums || [])).catch(() => {});
      api.listWatermarks().then((r) => setWatermarkPresets(r.presets || [])).catch(() => {});
    }
  }, [open, user]);

  useEffect(() => {
    if (open && initialFiles.length > 0) {
      enqueueFiles(initialFiles);
    }
  }, [open, initialFiles]);

  useEffect(() => {
    if (open && initialRemoteUrl) {
      setTab('remote');
      setRemoteUrl(initialRemoteUrl);
    }
  }, [open, initialRemoteUrl]);

  useEffect(() => {
    if (!editingFile) {
      setEditPreview('');
      return;
    }
    const url = URL.createObjectURL(editingFile);
    setEditPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [editingFile]);

  const enqueueFiles = (files: File[]) => {
    const valid = files.filter((f) => f.type.startsWith('image/'));
    if (valid.length === 0) return;
    const newItems: QueueItem[] = valid.map((file) => ({
      id: `${Date.now()}-${Math.random()}`,
      file,
      pct: 0,
      stage: t('uploadStudio.queued'),
      done: false,
    }));
    setQueue((prev) => [...newItems, ...prev]);

    const baseAlias = customAlias.trim();
    const concurrency = 4;
    let cursor = 0;
    const runWorker = async () => {
      while (cursor < newItems.length) {
        const idx = cursor++;
        const item = newItems[idx];
        const aliasForItem = baseAlias ? (newItems.length === 1 ? baseAlias : `${baseAlias}_${idx + 1}`) : '';
        try {
          const res = await directUploadFile(item.file, {
            engine,
            album_id: albumId ? Number(albumId) : null,
            visibility,
            password,
            expire_hours: expireHours,
            custom_alias: aliasForItem,
            strip_gps: stripGps,
            convert_webp: convertWebp,
            watermark_preset: watermarkId ? watermarkPresets.find((w) => String(w.id) === watermarkId) || null : null,
            client_compress: clientCompress,
            quality,
            max_width: maxWidth,
            onProgress: (pct, stage) => {
              setQueue((prev) => prev.map((q) => (q.id === item.id ? { ...q, pct, stage } : q)));
            },
            onTransformSkipped: (names) => {
              setQueue((prev) => prev.map((q) => (q.id === item.id ? { ...q, skippedTransforms: names } : q)));
            },
          });
          setQueue((prev) =>
            prev.map((q) =>
              q.id === item.id
                ? { ...q, pct: 100, done: true, instant: res.instant, asset: res.asset, stage: res.instant ? t('uploadStudio.instantDone') : t('uploadStudio.stored') }
                : q
            )
          );
          onUploaded();
        } catch (e: unknown) {
          const msg = e instanceof Error ? e.message : t('uploadStudio.uploadFailed');
          setQueue((prev) => prev.map((q) => (q.id === item.id ? { ...q, error: msg, stage: msg } : q)));
        }
      }
    };
    Array.from({ length: Math.min(concurrency, newItems.length) }).forEach(() => {
      void runWorker();
    });
  };

  const handlePasteClipboard = async () => {
    try {
      const items = await navigator.clipboard.read();
      const files: File[] = [];
      for (const item of items) {
        const imgType = item.types.find((type) => type.startsWith('image/'));
        if (imgType) {
          const blob = await item.getType(imgType);
          const ext = imgType.split('/')[1] || 'png';
          files.push(new File([blob], `clipboard-${Date.now()}.${ext}`, { type: imgType }));
        }
      }
      if (files.length === 0) {
        toast(t('uploadStudio.noClipboardImage'), 'error');
        return;
      }
      enqueueFiles(files);
    } catch {
      toast(t('uploadStudio.clipboardDenied'), 'error');
    }
  };

  const applyEditAndUpload = async () => {
    if (!editingFile) return;
    try {
      const transformed = await transformImageFile(editingFile, rotateDeg, flipH, cropAspect);
      setEditingFile(null);
      setRotateDeg(0);
      setFlipH(false);
      setCropAspect('free');
      enqueueFiles([transformed]);
    } catch {
      toast(t('uploadStudio.editFailed'), 'error');
    }
  };

  const handleRemote = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!remoteUrl.trim()) return;
    setRemoteBusy(true);
    try {
      const res = await api.remoteUpload(remoteUrl.trim(), engine, albumId ? Number(albumId) : null, visibility);
      toast(res.instant ? t('uploadStudio.remoteInstant') : t('uploadStudio.remoteDone'));
      setRemoteUrl('');
      onUploaded();
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('uploadStudio.remoteFailed'), 'error');
    } finally {
      setRemoteBusy(false);
    }
  };

  const completedAssets = queue.filter((q) => q.done && q.asset).map((q) => q.asset!);

  const copyAllDone = async () => {
    if (completedAssets.length === 0) return;
    const text = formatAssetLinksBatch(completedAssets, batchFmt);
    const ok = await copyToClipboard(text);
    if (!ok) {
      toast(t('uploadStudio.copyFailedManual'), 'error');
      return;
    }
    setCopiedBatch(true);
    toast(t('uploadStudio.linksCopied', { count: completedAssets.length }));
    setTimeout(() => setCopiedBatch(false), 1500);
  };

  return (
    <Dialog.Root open={open} onOpenChange={(v) => !v && onClose()}>
      <AnimatePresence>
        {open && (
          <Dialog.Portal forceMount>
            <Dialog.Overlay asChild>
              <motion.div
                initial={{ opacity: 0 }}
                animate={{ opacity: 1 }}
                exit={{ opacity: 0 }}
                className="overlay z-[100]"
              />
            </Dialog.Overlay>
            <Dialog.Content asChild>
              <div className="dialog-wrap z-[101] pointer-events-none">
                <motion.div
                  initial={{ opacity: 0, scale: 0.96, y: 10 }}
                  animate={{ opacity: 1, scale: 1, y: 0 }}
                  exit={{ opacity: 0, scale: 0.96, y: 10 }}
                  transition={{ duration: 0.18, ease: 'easeOut' }}
                  className="pointer-events-auto w-full sm:max-w-2xl rounded-t-sheet sm:rounded-sheet bg-white dark:bg-[#141418] border border-black/[0.08] dark:border-white/[0.08] shadow-float dark:shadow-float-dark overflow-hidden max-h-[calc(100dvh-env(safe-area-inset-top)-0.75rem)] sm:max-h-[min(88dvh,54rem)] flex flex-col"
                >
                  <div className="shrink-0 px-4 sm:px-6 pt-3 sm:pt-4 pb-3 border-b border-black/[0.06] dark:border-white/[0.07]">
                    <div className="sheet-handle !mt-0 !mb-2.5" aria-hidden />
                    <div className="flex items-center justify-between gap-3">
                    <Dialog.Title className="flex items-center gap-2.5 font-semibold text-sm tracking-tight">
                      <span className="icon-tile w-8 h-8 rounded-lg">
                        <UploadCloud className="w-4 h-4" />
                      </span>
                      {t('uploadStudio.title')}
                    </Dialog.Title>
                    <button onClick={onClose} aria-label={t('common.close')} className="btn-icon -mr-1.5">
                      <X className="w-4 h-4" />
                    </button>
                    </div>
                  </div>

                  <div className="px-4 sm:px-6 pt-4 sm:pt-5 pb-[max(1.25rem,calc(env(safe-area-inset-bottom)+1rem))] sm:pb-6 overflow-y-auto overscroll-contain space-y-5">
                    {/* Quick Image Crop/Rotate Editor Overlay */}
                    {editingFile && editPreview ? (
                      <div className="space-y-4">
                        <div className="flex items-center justify-between text-xs">
                          <span className="font-medium truncate min-w-0">{t('uploadStudio.editing', { name: editingFile.name })}</span>
                          <button onClick={() => setEditingFile(null)} className="btn-ghost btn-sm shrink-0">
                            {t('uploadStudio.cancelEdit')}
                          </button>
                        </div>
                        <div className="h-56 sm:h-72 well flex items-center justify-center overflow-hidden p-4 bg-[repeating-conic-gradient(rgba(0,0,0,0.04)_0%_25%,transparent_0%_50%)] dark:bg-[repeating-conic-gradient(rgba(255,255,255,0.03)_0%_25%,transparent_0%_50%)] [background-size:20px_20px]">
                          <img
                            src={editPreview}
                            alt={t('uploadStudio.previewAlt')}
                            style={{
                              transform: `rotate(${rotateDeg}deg) scaleX(${flipH ? -1 : 1})`,
                              aspectRatio: cropAspect === 'free' ? undefined : cropAspect.replace(':', '/'),
                            }}
                            className={`max-h-full max-w-full transition-transform ${cropAspect === 'free' ? 'object-contain' : 'object-cover rounded-lg'}`}
                          />
                        </div>
                        <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <button
                              type="button"
                              onClick={() => setRotateDeg((d) => (d + 90) % 360)}
                              className="chip"
                            >
                              <RotateCw className="w-3.5 h-3.5" /> {t('uploadStudio.rotate')}
                            </button>
                            <button
                              type="button"
                              onClick={() => setFlipH((v) => !v)}
                              className="chip"
                            >
                              <FlipHorizontal className="w-3.5 h-3.5" /> {t('uploadStudio.flip')}
                            </button>
                            {(['free', '1:1', '16:9', '4:3'] as const).map((r) => (
                              <button
                                key={r}
                                type="button"
                                onClick={() => setCropAspect(r)}
                                className={`chip ${cropAspect === r ? 'chip-active' : ''}`}
                              >
                                {r === 'free' ? t('uploadStudio.originalRatio') : r}
                              </button>
                            ))}
                          </div>
                          <button
                            type="button"
                            onClick={applyEditAndUpload}
                            className="btn-primary w-full sm:w-auto"
                          >
                            {t('uploadStudio.applyAndUpload')}
                          </button>
                        </div>
                      </div>
                    ) : (
                      <Tabs.Root value={tab} onValueChange={(v) => setTab(v as 'file' | 'remote')}>
                        <div className="flex flex-wrap items-center justify-between gap-2.5 mb-4">
                          <Tabs.List className="seg">
                            <Tabs.Trigger
                              value="file"
                              className="seg-item data-[state=active]:bg-white dark:data-[state=active]:bg-white/[0.1] data-[state=active]:text-neutral-900 dark:data-[state=active]:text-white data-[state=active]:shadow-[0_1px_3px_rgba(0,0,0,0.08)]"
                            >
                              <UploadCloud className="w-3.5 h-3.5" /> {t('uploadStudio.tabFile')}
                            </Tabs.Trigger>
                            <Tabs.Trigger
                              value="remote"
                              className="seg-item data-[state=active]:bg-white dark:data-[state=active]:bg-white/[0.1] data-[state=active]:text-neutral-900 dark:data-[state=active]:text-white data-[state=active]:shadow-[0_1px_3px_rgba(0,0,0,0.08)]"
                            >
                              <Link2 className="w-3.5 h-3.5" /> {t('uploadStudio.tabRemote')}
                            </Tabs.Trigger>
                          </Tabs.List>

                          <div className="flex flex-wrap items-center gap-1.5 text-xs">
                            <button
                              type="button"
                              onClick={handlePasteClipboard}
                              className="chip"
                            >
                              <ClipboardPaste className="w-3.5 h-3.5" /> {t('uploadStudio.pasteClipboard')}
                            </button>
                            <button
                              type="button"
                              onClick={() => editInputRef.current?.click()}
                              className="chip"
                            >
                              <Crop className="w-3.5 h-3.5" /> {t('uploadStudio.cropUpload')}
                            </button>
                            <input
                              ref={editInputRef}
                              type="file"
                              accept="image/*"
                              className="hidden"
                              onChange={(e) => {
                                const f = e.target.files?.[0];
                                if (f) setEditingFile(f);
                                e.target.value = '';
                              }}
                            />
                          </div>
                        </div>

                        {/* Shared Options Grid */}
                        <div className="grid grid-cols-2 sm:grid-cols-4 gap-x-2.5 gap-y-3 mb-3 text-xs">
                          <div>
                            <label className="label">{t('uploadStudio.engine')}</label>
                            <select
                              value={engine}
                              onChange={(e) => setEngine(e.target.value)}
                              className="select"
                            >
                              <option value="smart">{t('uploadStudio.smartRouting')}</option>
                              {storageEngines.map((e) => <option key={e.name} value={e.name}>{e.label}</option>)}
                            </select>
                            {storageError && <p role="alert" className="hint !text-rose-500">{storageError}</p>}
                          </div>
                          <div>
                            <label className="label">{t('uploadStudio.album')}</label>
                            <select
                              value={albumId}
                              onChange={(e) => setAlbumId(e.target.value)}
                              className="select"
                            >
                              <option value="">{t('uploadStudio.rootAlbum')}</option>
                              {albums.map((al) => (
                                <option key={al.id} value={al.id}>{al.title}</option>
                              ))}
                            </select>
                          </div>
                          <div>
                            <label className="label">{t('uploadStudio.visibility')}</label>
                            <select
                              value={visibility}
                              onChange={(e) => setVisibility(e.target.value as 'public' | 'unlisted' | 'private' | 'password')}
                              className="select"
                            >
                              <option value="public">{t('uploadStudio.visibilityPublic')}</option>
                              <option value="unlisted">{t('gallery.visibility.unlisted')}</option>
                              <option value="private">{t('gallery.visibility.private')}</option>
                              <option value="password">{t('gallery.visibility.password')}</option>
                            </select>
                          </div>
                          <div>
                            <label className="label">{t('uploadStudio.expiry')}</label>
                            <select
                              value={expireHours}
                              onChange={(e) => setExpireHours(Number(e.target.value))}
                              className="select"
                            >
                              <option value={0}>{t('uploadStudio.expireNever')}</option>
                              <option value={1}>{t('uploadStudio.expire1h')}</option>
                              <option value={24}>{t('uploadStudio.expire24h')}</option>
                              <option value={168}>{t('uploadStudio.expire7d')}</option>
                            </select>
                          </div>
                        </div>

                        {watermarkPresets.length > 0 && (
                          <div className="mb-3 text-xs">
                            <label className="label">{t('uploadStudio.watermark')}</label>
                            <select
                              value={watermarkId}
                              onChange={(e) => setWatermarkId(e.target.value)}
                              className="select"
                            >
                              <option value="">{t('uploadStudio.noWatermark')}</option>
                              {watermarkPresets.map((w) => (
                                <option key={w.id} value={w.id}>
                                  {w.name} ({w.mode === 'image' ? 'Logo' : w.text_content}{w.is_default ? ` · ${t('uploadStudio.defaultTag')}` : ''})
                                </option>
                              ))}
                            </select>
                          </div>
                        )}
                        <input
                          value={customAlias}
                          onChange={(e) => setCustomAlias(e.target.value)}
                          placeholder={t('uploadStudio.aliasPlaceholder')}
                          className="input mb-3 font-mono"
                        />
                        {visibility === 'password' && (
                          <input
                            type="password"
                            value={password}
                            onChange={(e) => setPassword(e.target.value)}
                            placeholder={t('uploadStudio.passwordPlaceholder')}
                            className="input mb-4"
                          />
                        )}

                        <Tabs.Content value="file" className="space-y-4">
                          <div className="well p-3.5 space-y-3 text-xs">
                            <div className="flex flex-wrap items-center gap-x-5 gap-y-1 text-neutral-600 dark:text-neutral-300">
                              <label className="flex items-center gap-2.5 min-h-[2.25rem] cursor-pointer">
                                <Switch.Root
                                  checked={stripGps}
                                  onCheckedChange={setStripGps}
                                  className="w-9 h-5 shrink-0 rounded-full bg-neutral-300 dark:bg-white/15 data-[state=checked]:bg-brand-500 dark:data-[state=checked]:bg-brand-500 relative transition-colors outline-none focus-visible:ring-2 focus-visible:ring-brand-500/60 focus-visible:ring-offset-2 focus-visible:ring-offset-white dark:focus-visible:ring-offset-[#141418]"
                                >
                                  <Switch.Thumb className="block w-4 h-4 rounded-full bg-white shadow-sm translate-x-0.5 data-[state=checked]:translate-x-[18px] transition-transform" />
                                </Switch.Root>
                                <span>{t('uploadStudio.stripGps')}</span>
                              </label>
                              <label className="flex items-center gap-2.5 min-h-[2.25rem] cursor-pointer">
                                <Switch.Root
                                  checked={convertWebp}
                                  onCheckedChange={setConvertWebp}
                                  className="w-9 h-5 shrink-0 rounded-full bg-neutral-300 dark:bg-white/15 data-[state=checked]:bg-brand-500 dark:data-[state=checked]:bg-brand-500 relative transition-colors outline-none focus-visible:ring-2 focus-visible:ring-brand-500/60 focus-visible:ring-offset-2 focus-visible:ring-offset-white dark:focus-visible:ring-offset-[#141418]"
                                >
                                  <Switch.Thumb className="block w-4 h-4 rounded-full bg-white shadow-sm translate-x-0.5 data-[state=checked]:translate-x-[18px] transition-transform" />
                                </Switch.Root>
                                <span>{t('uploadStudio.convertWebp')}</span>
                              </label>
                              <label className="flex items-center gap-2.5 min-h-[2.25rem] cursor-pointer">
                                <Switch.Root
                                  checked={clientCompress}
                                  onCheckedChange={setClientCompress}
                                  className="w-9 h-5 shrink-0 rounded-full bg-neutral-300 dark:bg-white/15 data-[state=checked]:bg-brand-500 dark:data-[state=checked]:bg-brand-500 relative transition-colors outline-none focus-visible:ring-2 focus-visible:ring-brand-500/60 focus-visible:ring-offset-2 focus-visible:ring-offset-white dark:focus-visible:ring-offset-[#141418]"
                                >
                                  <Switch.Thumb className="block w-4 h-4 rounded-full bg-white shadow-sm translate-x-0.5 data-[state=checked]:translate-x-[18px] transition-transform" />
                                </Switch.Root>
                                <span>{t('uploadStudio.clientCompress')}</span>
                              </label>
                            </div>

                            {(clientCompress || convertWebp) && (
                              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-2 border-t border-black/[0.05] dark:border-white/[0.06]">
                                <div>
                                  <div className="flex items-center justify-between text-2xs font-medium text-neutral-500 dark:text-neutral-400 mb-1.5">
                                    <span className="flex items-center gap-1"><SlidersHorizontal className="w-3 h-3" /> {t('uploadStudio.quality')}</span>
                                    <span className="font-mono tabular-nums text-brand-600 dark:text-brand-300">{Math.round(quality * 100)}%</span>
                                  </div>
                                  <input
                                    type="range"
                                    min={0.5}
                                    max={1}
                                    step={0.05}
                                    value={quality}
                                    onChange={(e) => setQuality(Number(e.target.value))}
                                    className="w-full h-9 cursor-pointer"
                                  />
                                </div>
                                <div>
                                  <label className="label">{t('uploadStudio.maxWidth')}</label>
                                  <select
                                    value={maxWidth}
                                    onChange={(e) => setMaxWidth(Number(e.target.value))}
                                    className="select select-sm"
                                  >
                                    <option value={0}>{t('uploadStudio.keepSize')}</option>
                                    <option value={2560}>{t('uploadStudio.max2560')}</option>
                                    <option value={1920}>{t('uploadStudio.max1920')}</option>
                                    <option value={1280}>{t('uploadStudio.max1280')}</option>
                                  </select>
                                </div>
                              </div>
                            )}
                          </div>

                          <div
                            onClick={() => fileInputRef.current?.click()}
                            onDragOver={(e) => e.preventDefault()}
                            onDrop={(e) => {
                              e.preventDefault();
                              if (e.dataTransfer.files?.length) enqueueFiles(Array.from(e.dataTransfer.files));
                            }}
                            className="group cursor-pointer rounded-card border-2 border-dashed border-black/[0.1] dark:border-white/[0.12] hover:border-brand-400/70 dark:hover:border-brand-400/50 hover:bg-brand-500/[0.03] px-4 py-8 sm:py-10 text-center transition-colors"
                          >
                            <span className="mx-auto mb-3 w-12 h-12 rounded-2xl bg-brand-500/10 dark:bg-brand-400/10 text-brand-600 dark:text-brand-300 flex items-center justify-center transition-transform group-hover:scale-105">
                              <UploadCloud className="w-6 h-6" />
                            </span>
                            <div className="text-sm font-medium">{t('uploadStudio.dropzone')}</div>
                            <div className="text-2xs text-neutral-400 mt-1">{t('uploadStudio.formats')}</div>
                            <input
                              ref={fileInputRef}
                              type="file"
                              accept="image/*"
                              multiple
                              className="hidden"
                              onChange={(e) => {
                                if (e.target.files?.length) enqueueFiles(Array.from(e.target.files));
                                e.target.value = '';
                              }}
                            />
                          </div>
                        </Tabs.Content>

                        <Tabs.Content value="remote">
                          <form onSubmit={handleRemote} className="flex flex-col sm:flex-row gap-2">
                            <input
                              type="url"
                              required
                              value={remoteUrl}
                              onChange={(e) => setRemoteUrl(e.target.value)}
                              placeholder="https://example.com/photo.jpg"
                              className="input flex-1 min-w-0 font-mono"
                            />
                            <button
                              disabled={remoteBusy}
                              type="submit"
                              className="btn-primary"
                            >
                              {remoteBusy ? t('uploadStudio.fetching') : t('uploadStudio.fetch')}
                            </button>
                          </form>
                        </Tabs.Content>
                      </Tabs.Root>
                    )}

                    {/* Upload Queue */}
                    {queue.length > 0 && (
                      <div className="space-y-2.5">
                        <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                          <span className="section-title !text-xs">{t('uploadStudio.queue')} <span className="badge font-mono tabular-nums">{t('uploadStudio.queueDone', { done: completedAssets.length, total: queue.length })}</span></span>
                          {completedAssets.length > 0 && (
                            <div className="flex items-center gap-1.5 min-w-0">
                              <select
                                value={batchFmt}
                                onChange={(e) => setBatchFmt(e.target.value as BatchLinkFormat)}
                                className="select select-sm !w-auto min-w-0 !text-2xs"
                              >
                                <option value="direct">{t('gallery.linkFormat.direct')}</option>
                                <option value="markdown">Markdown</option>
                                <option value="markdown_link">{t('gallery.linkFormat.markdownLink')}</option>
                                <option value="html">HTML</option>
                                <option value="bbcode">BBCode</option>
                                <option value="webp">{t('uploadStudio.webpLink')}</option>
                              </select>
                              <button
                                type="button"
                                onClick={copyAllDone}
                                className="btn-primary btn-sm !text-2xs shrink-0"
                              >
                                {copiedBatch ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
                                <span>{t('uploadStudio.copyAll', { count: completedAssets.length })}</span>
                              </button>
                            </div>
                          )}
                        </div>

                        <div className="space-y-2 max-h-64 sm:max-h-72 overflow-y-auto overscroll-contain -mr-1 pr-1">
                          {queue.map((item) => (
                            <div key={item.id} className="well p-3 text-xs space-y-2">
                              <div className="flex items-center justify-between gap-2">
                                <span className="font-medium truncate min-w-0">{item.file.name}</span>
                                <div className="flex items-center gap-1.5 shrink-0">
                                  <span className={`text-2xs flex items-center gap-1 ${item.error ? 'text-rose-500' : item.done ? 'text-emerald-500' : 'text-neutral-400'}`}>
                                    {item.instant && <Zap className="w-3 h-3" />}
                                    {item.done && !item.instant && <CheckCircle2 className="w-3 h-3" />}
                                    {item.stage}
                                  </span>
                                  {item.error && (
                                    <button
                                      type="button"
                                      onClick={() => {
                                        setQueue((prev) => prev.filter((q) => q.id !== item.id));
                                        enqueueFiles([item.file]);
                                      }}
                                      className="btn-danger min-h-[1.75rem] px-2.5 rounded-lg !text-3xs"
                                    >
                                      {t('common.retry')}
                                    </button>
                                  )}
                                </div>
                              </div>
                              <div className="progress-track">
                                <div
                                  className={`progress-bar ${item.error ? '!bg-none bg-rose-500' : item.done ? '!bg-none bg-emerald-500' : ''}`}
                                  style={{ width: `${item.pct}%` }}
                                />
                              </div>
                              {item.skippedTransforms && item.skippedTransforms.length > 0 && (
                                <div className="rounded-lg bg-amber-500/10 text-amber-700 dark:text-amber-300 ring-1 ring-inset ring-amber-500/20 px-2.5 py-2 leading-relaxed">
                                  {t('uploadStudio.skippedTransforms', { list: item.skippedTransforms.join(t('common.listSeparator')) })}
                                </div>
                              )}
                              {item.asset && (
                                <div className="flex items-center justify-between gap-2 pt-1">
                                  <span className="font-mono text-2xs text-neutral-400 truncate min-w-0">{item.asset.direct_url}</span>
                                  <div className="flex items-center gap-1 shrink-0">
                                    <button
                                      onClick={async () => {
                                        const ok = await copyToClipboard(item.asset!.direct_url);
                                        toast(ok ? t('uploadStudio.directCopied') : t('common.copyFailed'), ok ? 'success' : 'error');
                                      }}
                                      className="btn-secondary min-h-[1.75rem] px-2.5 rounded-lg !text-3xs font-mono"
                                    >
                                      URL
                                    </button>
                                    <button
                                      onClick={async () => {
                                        const ok = await copyToClipboard(`![${item.asset!.original_name}](${item.asset!.direct_url})`);
                                        toast(ok ? t('uploadStudio.markdownCopied') : t('common.copyFailed'), ok ? 'success' : 'error');
                                      }}
                                      className="btn-secondary min-h-[1.75rem] px-2.5 rounded-lg !text-3xs font-mono"
                                    >
                                      MD
                                    </button>
                                  </div>
                                </div>
                              )}
                            </div>
                          ))}
                        </div>
                      </div>
                    )}
                  </div>
                </motion.div>
              </div>
            </Dialog.Content>
          </Dialog.Portal>
        )}
      </AnimatePresence>
    </Dialog.Root>
  );
};
