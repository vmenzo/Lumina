'use client';

import React, { Suspense, useCallback, useEffect, useMemo, useState } from 'react';
import { useSearchParams } from 'next/navigation';
import { motion, AnimatePresence } from 'motion/react';
import { Search, Trash2, ArrowRightLeft, Tag, CheckSquare, Square, Download, UploadCloud, Star, FileSpreadsheet, Sparkles } from 'lucide-react';
import { api, copyToClipboard, formatAssetLinksBatch, type BatchLinkFormat } from '@/lib/api';
import type { Album, Asset } from '@/types';
import { Protected, useAppRefresh } from '@/components/AppShell';
import { JustifiedGrid } from '@/components/JustifiedGrid';
import { Lightbox } from '@/components/Lightbox';
import { useToast } from '@/context/ToastContext';
import { useStorageEngines, storageEngineLabel } from '@/hooks/useStorageEngines';
import { BatchAIAnalysis } from '@/components/BatchAIAnalysis';
import { useI18n, useT } from '@/i18n';

function matchColorGroup(hex: string, group: string): boolean {
  if (!group || !hex.startsWith('#') || hex.length < 7) return true;
  const r = parseInt(hex.slice(1, 3), 16);
  const g = parseInt(hex.slice(3, 5), 16);
  const b = parseInt(hex.slice(5, 7), 16);
  const max = Math.max(r, g, b);
  const min = Math.min(r, g, b);
  if (group === 'mono') return max - min < 28;
  if (group === 'warm') return r > g + 25 && r > b + 25;
  if (group === 'amber') return r > 150 && g > 110 && b < 110;
  if (group === 'green') return g > r + 15 && g > b + 15;
  if (group === 'blue') return b > r + 20 && b >= g;
  if (group === 'violet') return r > 100 && b > 120 && g < r;
  return true;
}

function GalleryContent() {
  const { refreshKey, openUpload } = useAppRefresh();
  const { toast } = useToast();
  const { t, fmt } = useI18n();
  const sp = useSearchParams();

  const [assets, setAssets] = useState<Asset[]>([]);
  const [albums, setAlbums] = useState<Album[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [hasMore, setHasMore] = useState(false);
  // Offset for pagination, tracked separately from assets.length: deleting
  // (or trashing) items shrinks the visible list, so using its length as
  // the offset re-fetched already-seen rows as duplicates.
  const [loadedCount, setLoadedCount] = useState(0);
  const [q, setQ] = useState(sp.get('q') || '');
  const [debouncedQ, setDebouncedQ] = useState(sp.get('q') || '');
  const [engine, setEngine] = useState('');
  const [visibility, setVisibility] = useState('');
  const [sortBy, setSortBy] = useState('latest');
  const [favOnly, setFavOnly] = useState(false);
  const [albumId, setAlbumId] = useState(sp.get('album_id') || '');
  const [colorFilter, setColorFilter] = useState(sp.get('color') || '');
  const [selected, setSelected] = useState<number[]>([]);
  const [active, setActive] = useState<Asset | null>(null);
  const [batchTag, setBatchTag] = useState('');
  const [aiOpen, setAiOpen] = useState(false);
  const [aiRunning, setAiRunning] = useState(false);
  const { engines: storageEngines, error: storageError } = useStorageEngines();

  useEffect(() => {
    setQ(sp.get('q') || '');
    setAlbumId(sp.get('album_id') || '');
    setColorFilter(sp.get('color') || '');
  }, [sp]);

  useEffect(() => {
    const timer = setTimeout(() => setDebouncedQ(q), 240);
    return () => clearTimeout(timer);
  }, [q]);

  useEffect(() => {
    api.listAlbums().then((r) => setAlbums(r.albums || [])).catch(() => {});
  }, [refreshKey]);

  const load = useCallback(async () => {
    setLoading((prev) => (assets.length === 0 ? true : prev));
    try {
      const params: Record<string, string> = { limit: '60', offset: '0' };
      if (debouncedQ.trim()) params.q = debouncedQ.trim();
      if (engine) params.engine = engine;
      if (visibility) params.visibility = visibility;
      if (sortBy) params.sort = sortBy;
      if (albumId) params.album_id = albumId;
      if (favOnly) params.favorite = 'true';
      const aRes = await api.listAssets(params);
      const list = aRes.assets || [];
      setAssets(list);
      setLoadedCount(list.length);
      setHasMore(list.length >= 60);
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('gallery.loadFailed'), 'error');
    } finally {
      setLoading(false);
    }
  }, [debouncedQ, engine, visibility, albumId, sortBy, favOnly, toast]);

  useEffect(() => {
    load();
  }, [load, refreshKey]);

  const loadMore = async () => {
    if (loadingMore || !hasMore) return;
    setLoadingMore(true);
    try {
      const params: Record<string, string> = { limit: '60', offset: String(loadedCount) };
      if (debouncedQ.trim()) params.q = debouncedQ.trim();
      if (engine) params.engine = engine;
      if (visibility) params.visibility = visibility;
      if (sortBy) params.sort = sortBy;
      if (albumId) params.album_id = albumId;
      if (favOnly) params.favorite = 'true';
      const aRes = await api.listAssets(params);
      const more = aRes.assets || [];
      // Dedupe by id: rows inserted or removed between pages can shift
      // the window even with a stable offset.
      setAssets((prev) => {
        const seen = new Set(prev.map((a) => a.id));
        return [...prev, ...more.filter((a) => !seen.has(a.id))];
      });
      setLoadedCount((prev) => prev + more.length);
      setHasMore(more.length >= 60);
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('gallery.loadMoreFailed'), 'error');
    } finally {
      setLoadingMore(false);
    }
  };

  const visibleAssets = useMemo(() => {
    if (!colorFilter) return assets;
    return assets.filter((a) => matchColorGroup(a.dominant_color, colorFilter));
  }, [assets, colorFilter]);

  const grouped = useMemo(() => {
    const map = new Map<string, Asset[]>();
    visibleAssets.forEach((a) => {
      const d = new Date(a.created_at);
      const key = fmt.date(d, { year: 'numeric', month: 'long' });
      if (!map.has(key)) map.set(key, []);
      map.get(key)!.push(a);
    });
    return Array.from(map.entries());
  }, [visibleAssets, fmt]);

  const toggleSelect = (id: number, e: React.MouseEvent) => {
    e.stopPropagation();
    setSelected((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const runBatch = async (action: string, extra: Record<string, unknown> = {}) => {
    if (selected.length === 0 || aiRunning) return;
    const ids = [...selected];
    if (action === 'trash') {
      setAssets((prev) => prev.filter((a) => !ids.includes(a.id)));
      setSelected([]);
    }
    try {
      const res = await api.batchAssets({ ids, action, ...extra });
      toast(t('gallery.processed', { count: res.processed }));
      if (action !== 'trash') {
        setSelected([]);
        load();
      }
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('gallery.batchFailed'), 'error');
      load();
    }
  };

  const exportCsv = () => {
    const header = t('gallery.csvHeader') + '\n';
    const rows = visibleAssets.map((x) =>
      [x.id, x.short_code, `"${x.original_name.replace(/"/g, '""')}"`, x.size_bytes, x.width, x.height, x.direct_url, `"![${x.original_name.replace(/"/g, '""')}](${x.direct_url})"`, `"${(x.tags || []).join(';')}"`].join(',')
    ).join('\n');
    const blob = new Blob(['﻿' + header + rows], { type: 'text/csv;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const el = document.createElement('a');
    el.href = url;
    el.download = 'lumina-assets-export.csv';
    el.click();
    URL.revokeObjectURL(url);
    toast(t('gallery.exported', { count: visibleAssets.length }));
  };

  // The batch toolbar is always a dark surface (scoped `dark` class), so shared controls render in their dark variant.
  const batchSelect = 'select select-sm w-auto shrink-0 xl:shrink';
  const batchBtn = 'btn-secondary btn-sm shrink-0';

  return (
    <div className="page page-wide space-y-5 sm:space-y-6">
      <div className="page-header">
        <div>
          <h1 className="page-title">{t('nav.gallery')}</h1>
          <p className="page-subtitle">
            {loading ? t('gallery.loadingImages') : t('gallery.subtitle', { count: visibleAssets.length })}
          </p>
        </div>
        <button onClick={openUpload} className="btn-primary hidden md:inline-flex self-start sm:self-auto">
          <UploadCloud className="w-4 h-4" /> {t('gallery.uploadImages')}
        </button>
      </div>

      {/* Filter Toolbar */}
      <div className="p-2.5 sm:p-3 rounded-card lumina-surface flex flex-col lg:flex-row lg:items-center justify-between gap-2.5">
        <div className="flex flex-col sm:flex-row sm:items-center gap-2 flex-1 min-w-0">
          <div className="input-group w-full sm:w-64 shrink-0">
            <Search className="input-icon" />
            <input
              value={q}
              onChange={(e) => setQ(e.target.value)}
              placeholder={t('gallery.searchPlaceholder')}
              aria-label={t('gallery.searchAria')}
              className="input input-sm"
            />
          </div>

          <div className="flex items-center gap-2 min-w-0 overflow-x-auto no-scrollbar -mx-2.5 px-2.5 sm:mx-0 sm:px-0 pb-0.5 sm:pb-0">
            <select value={engine} onChange={(e) => setEngine(e.target.value)} aria-label={t('gallery.engineAria')} className="select select-sm w-auto shrink-0">
              <option value="">{t('gallery.allEngines')}</option>
              {Array.from(new Set(['local', 'r2', ...storageEngines.map((e) => e.name), ...assets.map((a) => a.storage_engine)])).map((name) => <option key={name} value={name}>{storageEngineLabel(name)}</option>)}
            </select>

            <select value={visibility} onChange={(e) => setVisibility(e.target.value)} aria-label={t('gallery.visibilityAria')} className="select select-sm w-auto shrink-0">
              <option value="">{t('gallery.allVisibility')}</option>
              <option value="public">{t('gallery.visibility.public')}</option>
              <option value="unlisted">{t('gallery.visibility.unlisted')}</option>
              <option value="private">{t('gallery.visibility.private')}</option>
              <option value="password">{t('gallery.visibility.password')}</option>
            </select>

            <select value={albumId} onChange={(e) => setAlbumId(e.target.value)} aria-label={t('gallery.albumAria')} className="select select-sm w-auto max-w-[11rem] shrink-0">
              <option value="">{t('gallery.allAlbums')}</option>
              {albums.map((al) => (
                <option key={al.id} value={al.id}>{al.title}</option>
              ))}
            </select>

            <select value={sortBy} onChange={(e) => setSortBy(e.target.value)} aria-label={t('gallery.sortAria')} className="select select-sm w-auto shrink-0">
              <option value="latest">{t('gallery.sort.latest')}</option>
              <option value="oldest">{t('gallery.sort.oldest')}</option>
              <option value="popular">{t('gallery.sort.popular')}</option>
              <option value="largest">{t('gallery.sort.largest')}</option>
              <option value="smallest">{t('gallery.sort.smallest')}</option>
              <option value="name">{t('gallery.sort.name')}</option>
            </select>

            {colorFilter && (
              <button onClick={() => setColorFilter('')} className="chip chip-active shrink-0">
                {t('gallery.clearColor', { color: colorFilter })}
              </button>
            )}
          </div>
        </div>

        <div className="flex items-center gap-1.5 text-xs shrink-0 border-t lg:border-t-0 border-black/[0.05] dark:border-white/[0.06] pt-2 lg:pt-0">
          <button
            onClick={() => setFavOnly((v) => !v)}
            aria-pressed={favOnly}
            className={`chip ${favOnly ? '!bg-amber-500/15 !border-amber-500/40 !text-amber-600 dark:!text-amber-400' : ''}`}
          >
            <Star className={`w-3.5 h-3.5 ${favOnly ? 'fill-amber-500 text-amber-500' : ''}`} />
            <span>{t('gallery.starred')}</span>
          </button>
          {visibleAssets.length > 0 && (
            <button onClick={exportCsv} className="btn-ghost btn-sm" title={t('gallery.exportTitle')}>
              <FileSpreadsheet className="w-3.5 h-3.5" />
              <span className="hidden sm:inline">{t('gallery.export')}</span>
            </button>
          )}
          {visibleAssets.length > 0 && (
            <button
              onClick={() => setSelected(selected.length === visibleAssets.length ? [] : visibleAssets.map((a) => a.id))}
              className={`btn-ghost btn-sm ml-auto lg:ml-0 ${selected.length > 0 ? 'text-brand-600 dark:text-brand-300' : ''}`}
            >
              {selected.length === visibleAssets.length ? <CheckSquare className="w-3.5 h-3.5" /> : <Square className="w-3.5 h-3.5" />}
              <span>{selected.length > 0 ? t('gallery.selectedShort', { count: selected.length }) : t('common.selectAll')}</span>
            </button>
          )}
        </div>
      </div>

      {/* Floating Batch Toolbar */}
      <AnimatePresence>
        {selected.length > 0 && (
          <motion.div
            initial={{ opacity: 0, y: 12 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: 12 }}
            className={`${aiOpen ? '' : 'sticky top-under-bar'} z-30 flex flex-col xl:flex-row xl:items-center justify-between gap-2.5 p-2.5 sm:px-3.5 rounded-card bg-[#141418]/95 backdrop-blur-xl border border-white/[0.09] text-white shadow-float-dark text-xs dark`}
          >
            <div className="flex items-center justify-between gap-2 px-1">
              <span className="flex items-center gap-2 font-medium tabular-nums">
                <span className="min-w-[1.5rem] h-6 px-1.5 rounded-full bg-brand-gradient text-white text-2xs font-semibold flex items-center justify-center">
                  {selected.length}
                </span>
                {t('gallery.selectedCount', { count: selected.length })}
              </span>
              <button type="button" onClick={() => setSelected([])} className="xl:hidden text-2xs text-white/60 hover:text-white px-2 min-h-[2.25rem]">
                {t('common.clearSelection')}
              </button>
            </div>
            <div className="flex items-center gap-2 overflow-x-auto no-scrollbar -mx-2.5 px-2.5 sm:mx-0 sm:px-0 xl:flex-wrap xl:justify-end">
              <button type="button" onClick={() => setAiOpen(true)} className="btn-primary btn-sm shrink-0">
                <Sparkles className="w-3.5 h-3.5" />{t('gallery.batchAI')}
              </button>
              <fieldset disabled={aiRunning} className="flex items-center gap-2 shrink-0 xl:flex-wrap disabled:opacity-50">
              <select aria-label={t('gallery.migrateAria')} value="" onChange={(e) => { if (e.target.value) void runBatch('migrate', { target_engine: e.target.value }); }} className={batchSelect}>
                <option value="">{t('gallery.migrateTo')}</option>
                {storageEngines.map((e) => <option key={e.name} value={e.name}>{e.label}</option>)}
              </select>
              {storageError && <span role="alert" className="text-rose-400 whitespace-nowrap">{storageError}</span>}
              <select
                aria-label={t('gallery.moveAlbumAria')}
                onChange={(e) => {
                  if (e.target.value === '__root__') {
                    runBatch('move_album', { album_id: 0 });
                  } else if (e.target.value) {
                    runBatch('move_album', { album_id: Number(e.target.value) });
                  }
                  e.target.value = '';
                }}
                defaultValue=""
                className={batchSelect}
              >
                <option value="" disabled>{t('gallery.moveAlbum')}</option>
                <option value="__root__">{t('gallery.removeFromAlbum')}</option>
                {albums.map((al) => (
                  <option key={al.id} value={al.id}>{al.title}</option>
                ))}
              </select>
              <div className="flex items-center gap-1.5 min-h-[2.25rem] bg-white/[0.05] border border-white/[0.08] rounded-lg pl-2.5 pr-1 shrink-0 focus-within:border-brand-500/70 focus-within:ring-4 focus-within:ring-brand-500/15">
                <Tag className="w-3.5 h-3.5 text-white/60" />
                <input
                  value={batchTag}
                  onChange={(e) => setBatchTag(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && batchTag.trim()) {
                      runBatch('add_tag', { tag: batchTag.trim() });
                      setBatchTag('');
                    }
                  }}
                  placeholder={t('gallery.batchTag')}
                  aria-label={t('gallery.batchTag')}
                  className="bg-transparent outline-none w-20 placeholder:text-white/45"
                />
                {batchTag.trim() && (
                  <button
                    type="button"
                    onClick={() => {
                      runBatch('add_tag', { tag: batchTag.trim() });
                      setBatchTag('');
                    }}
                    className="w-7 h-7 rounded-md bg-white/20 hover:bg-white/30 text-xs font-medium"
                  >
                    +
                  </button>
                )}
              </div>
              <select
                aria-label={t('gallery.copyLinksAria')}
                onChange={async (e) => {
                  const fmt = e.target.value as BatchLinkFormat;
                  if (!fmt) return;
                  const picked = visibleAssets.filter((a) => selected.includes(a.id));
                  const ok = await copyToClipboard(formatAssetLinksBatch(picked, fmt));
                  toast(ok ? t('gallery.linksCopied', { count: picked.length }) : t('gallery.copyFailedManual'), ok ? 'success' : 'error');
                  e.target.value = '';
                }}
                defaultValue=""
                className={batchSelect}
              >
                <option value="" disabled>{t('gallery.copyLinks')}</option>
                <option value="direct">{t('gallery.linkFormat.direct')}</option>
                <option value="markdown">Markdown</option>
                <option value="markdown_link">{t('gallery.linkFormat.markdownLink')}</option>
                <option value="html">HTML</option>
                <option value="bbcode">BBCode</option>
              </select>
              <select
                aria-label={t('gallery.batchVisibilityAria')}
                onChange={(e) => {
                  if (e.target.value) runBatch('visibility', { visibility: e.target.value });
                  e.target.value = '';
                }}
                defaultValue=""
                className={batchSelect}
              >
                <option value="" disabled>{t('gallery.batchVisibility')}</option>
                <option value="public">{t('gallery.setVisibility.public')}</option>
                <option value="unlisted">{t('gallery.setVisibility.unlisted')}</option>
                <option value="private">{t('gallery.setVisibility.private')}</option>
              </select>
              <button onClick={() => api.downloadZip(selected).catch((e) => toast(e.message, 'error'))} className={batchBtn}>
                <Download className="w-3.5 h-3.5" /> {t('gallery.downloadZip')}
              </button>
              <button
                onClick={() => runBatch('trash')}
                className="btn-danger-solid btn-sm shrink-0"
              >
                <Trash2 className="w-3.5 h-3.5" /> {t('gallery.moveToTrash')}
              </button>
              </fieldset>
            </div>
          </motion.div>
        )}
      </AnimatePresence>

      {aiOpen && <BatchAIAnalysis
        assets={assets.filter((asset) => selected.includes(asset.id))}
        onAssetUpdated={(updated) => {
          setAssets((current) => current.map((asset) => asset.id === updated.id ? updated : asset));
          setActive((current) => current?.id === updated.id ? updated : current);
        }}
        onRunningChange={setAiRunning}
        onClose={() => setAiOpen(false)}
      />}

      {/* Justified Gallery Canvas */}
      {loading ? (
        <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 2xl:grid-cols-6 gap-1.5 sm:gap-2.5">
          {Array.from({ length: 12 }).map((_, i) => (
            <div key={i} className={`skeleton rounded-2xl ${i % 3 === 0 ? 'h-44 sm:h-60' : 'h-36 sm:h-52'}`} />
          ))}
        </div>
      ) : visibleAssets.length === 0 ? (
        <button onClick={openUpload} className="empty-state w-full group hover:border-brand-400/50 hover:bg-brand-500/[0.03] transition-colors">
          <span className="icon-tile w-14 h-14 rounded-2xl group-hover:scale-105 transition-transform">
            <UploadCloud className="w-7 h-7" />
          </span>
          <span className="text-sm font-medium text-neutral-800 dark:text-neutral-100">{t('gallery.empty')}</span>
        </button>
      ) : (
        <div className="space-y-8 sm:space-y-10">
          {grouped.map(([month, list]) => (
            <section key={month} className="space-y-3">
              <div className="section-header">
                <h2 className="section-title">{month}</h2>
                <span className="badge font-mono tabular-nums">{t('gallery.items', { count: list.length })}</span>
              </div>
              <JustifiedGrid
                assets={list}
                selectable
                selectedIds={selected}
                onToggleSelect={toggleSelect}
                onOpenLightbox={setActive}
              />
            </section>
          ))}
        </div>
      )}

      {hasMore && !loading && (
        <div className="flex justify-center pt-2">
          <button disabled={loadingMore} onClick={loadMore} className="btn-secondary min-w-[10rem]">
            {loadingMore ? t('common.loading') : t('gallery.loadMore')}
          </button>
        </div>
      )}

      <Lightbox
        asset={active}
        assets={visibleAssets}
        onClose={() => setActive(null)}
        onSelect={setActive}
        onUpdated={load}
        canManage
      />
    </div>
  );
}

export default function GalleryPage() {
  const t = useT();
  return (
    <Protected>
      <Suspense fallback={<div className="loading-text">{t('gallery.loadingGallery')}</div>}>
        <GalleryContent />
      </Suspense>
    </Protected>
  );
}
