'use client';

import React, { useCallback, useEffect, useState } from 'react';
import { Sparkles, Clock, UploadCloud, Search, X, Compass } from 'lucide-react';
import { api } from '@/lib/api';
import type { Asset } from '@/types';
import { JustifiedGrid } from '@/components/JustifiedGrid';
import { Lightbox } from '@/components/Lightbox';
import { useAppRefresh } from '@/components/AppShell';
import { useT } from '@/i18n';

const PAGE_SIZE = 40;

export default function ExplorePage() {
  const { refreshKey, openUpload } = useAppRefresh();
  const t = useT();
  const [assets, setAssets] = useState<Asset[]>([]);
  const [site, setSite] = useState<Record<string, unknown>>({});
  const [sort, setSort] = useState<'latest' | 'popular'>('latest');
  const [query, setQuery] = useState('');
  const [appliedQuery, setAppliedQuery] = useState('');
  const [hasMore, setHasMore] = useState(false);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [active, setActive] = useState<Asset | null>(null);

  const loadPage = useCallback(
    async (offset: number, append: boolean) => {
      if (append) setLoadingMore(true);
      else setLoading(true);
      try {
        const res = await api.explore(sort, appliedQuery, offset, PAGE_SIZE);
        const list = res.assets || [];
        setAssets((prev) => (append ? [...prev, ...list] : list));
        setSite(res.site || {});
        setHasMore(Boolean(res.has_more));
        setTotal(res.total ?? list.length);
      } finally {
        setLoading(false);
        setLoadingMore(false);
      }
    },
    [sort, appliedQuery]
  );

  useEffect(() => {
    loadPage(0, false);
  }, [loadPage, refreshKey]);

  const onSearchSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    setAppliedQuery(query.trim());
  };

  return (
    <div className="page page-wide space-y-5 sm:space-y-6">
      <div className="relative overflow-hidden p-4 sm:p-6 rounded-sheet lumina-surface flex flex-col md:flex-row md:items-end justify-between gap-4">
        <div aria-hidden className="pointer-events-none absolute -top-24 -right-16 w-72 h-72 rounded-full bg-brand-gradient opacity-[0.12] blur-3xl" />
        <div className="relative min-w-0">
          <div className="eyebrow mb-1.5 flex items-center gap-1.5">
            <Compass className="w-3 h-3" /> {t('explore.eyebrow')}
          </div>
          <h1 className="page-title truncate">{String(site.site_name || t('nav.explore'))}</h1>
          <p className="page-subtitle">
            {site.site_subtitle ? String(site.site_subtitle) : t('explore.total', { count: total })}
          </p>
        </div>

        <div className="relative flex flex-col min-[420px]:flex-row min-[420px]:items-center gap-2 w-full md:w-auto">
          <form onSubmit={onSearchSubmit} className="input-group flex-1 md:flex-initial">
            <Search className="input-icon" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t('explore.searchPlaceholder')}
              aria-label={t('explore.searchAria')}
              className="input md:w-64 pr-9"
            />
            {query && (
              <button
                type="button"
                aria-label={t('explore.clearSearch')}
                onClick={() => {
                  setQuery('');
                  setAppliedQuery('');
                }}
                className="absolute right-1 w-8 h-8 rounded-lg flex items-center justify-center text-neutral-400 hover:text-neutral-700 dark:hover:text-white"
              >
                <X className="w-3.5 h-3.5" />
              </button>
            )}
          </form>

          <div className="seg shrink-0 self-start min-[420px]:self-auto" role="group" aria-label={t('explore.sort')}>
            <button
              onClick={() => setSort('latest')}
              aria-pressed={sort === 'latest'}
              className={`seg-item ${sort === 'latest' ? 'seg-item-active' : ''}`}
            >
              <Clock className={`w-3.5 h-3.5 ${sort === 'latest' ? 'text-brand-500' : ''}`} /> {t('explore.latest')}
            </button>
            <button
              onClick={() => setSort('popular')}
              aria-pressed={sort === 'popular'}
              className={`seg-item ${sort === 'popular' ? 'seg-item-active' : ''}`}
            >
              <Sparkles className={`w-3.5 h-3.5 ${sort === 'popular' ? 'text-brand-500' : ''}`} /> {t('explore.popular')}
            </button>
          </div>
        </div>
      </div>

      {loading ? (
        <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 2xl:grid-cols-6 gap-1.5 sm:gap-2.5">
          {Array.from({ length: 12 }).map((_, i) => (
            <div key={i} className={`skeleton rounded-2xl ${i % 3 === 0 ? 'h-44 sm:h-60' : 'h-36 sm:h-52'}`} />
          ))}
        </div>
      ) : assets.length === 0 ? (
        <button onClick={openUpload} className="empty-state w-full group hover:border-brand-400/50 hover:bg-brand-500/[0.03] transition-colors">
          <span className="icon-tile w-14 h-14 rounded-2xl group-hover:scale-105 transition-transform">
            <UploadCloud className="w-7 h-7" />
          </span>
          <span className="text-sm font-medium text-neutral-800 dark:text-neutral-100">
            {appliedQuery ? t('explore.noResults', { query: appliedQuery }) : t('explore.empty')}
          </span>
        </button>
      ) : (
        <>
          <JustifiedGrid assets={assets} onOpenLightbox={setActive} />
          {hasMore && (
            <div className="flex justify-center pt-2">
              <button disabled={loadingMore} onClick={() => loadPage(assets.length, true)} className="btn-secondary">
                {loadingMore ? t('common.loading') : t('explore.loadMore', { shown: assets.length, total })}
              </button>
            </div>
          )}
        </>
      )}

      <Lightbox asset={active} assets={assets} onClose={() => setActive(null)} onSelect={setActive} />
    </div>
  );
}
