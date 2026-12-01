'use client';

import React, { useEffect, useState } from 'react';
import { useParams } from 'next/navigation';
import Link from 'next/link';
import { Globe, FolderKanban, Eye, Image as ImageIcon } from 'lucide-react';
import { api } from '@/lib/api';
import type { Album, Asset, User } from '@/types';
import { JustifiedGrid } from '@/components/JustifiedGrid';
import { Lightbox } from '@/components/Lightbox';
import { useI18n } from '@/i18n';

export default function PublicUserProfilePage() {
  const params = useParams<{ username: string }>();
  // Next.js 的 useParams() 返回的已是解码后的用户名，再调 decodeURIComponent
  // 会对含 % 的用户名（如 /u/100%）抛 URIError 导致白屏。
  const username = params?.username || '';
  const { t, fmt } = useI18n();

  const [profile, setProfile] = useState<User | null>(null);
  const [albums, setAlbums] = useState<Album[]>([]);
  const [assets, setAssets] = useState<Asset[]>([]);
  const [stats, setStats] = useState<Record<string, number>>({});
  const [active, setActive] = useState<Asset | null>(null);
  const [errMsg, setErrMsg] = useState('');

  useEffect(() => {
    if (!username) return;
    api
      .publicProfile(username)
      .then((res) => {
        setProfile(res.user);
        setAlbums(res.albums || []);
        setAssets(res.assets || []);
        setStats(res.stats || {});
      })
      .catch((e) => setErrMsg(e.message || t('userPage.loadFailed')));
  }, [username]);

  if (errMsg) {
    return <div className="loading-text px-4">{errMsg}</div>;
  }
  if (!profile) {
    return <div className="loading-text">{t('userPage.loading')}</div>;
  }

  return (
    <div className="page page-wide">
      <header className="card overflow-hidden">
        <div aria-hidden className="h-20 sm:h-28 bg-brand-gradient opacity-90 dark:opacity-80 relative">
          <div className="absolute inset-0 bg-[radial-gradient(ellipse_at_30%_0%,rgba(255,255,255,0.35),transparent_60%)]" />
        </div>
        <div className="px-4 sm:px-6 pb-5 sm:pb-6 -mt-9 sm:-mt-11 flex flex-col md:flex-row md:items-end justify-between gap-4 md:gap-6">
          <div className="flex flex-col sm:flex-row sm:items-end gap-3 sm:gap-4 min-w-0">
            <div className="w-[72px] h-[72px] sm:w-[88px] sm:h-[88px] rounded-full p-[3px] bg-brand-gradient shadow-glow shrink-0">
              <div className="w-full h-full rounded-full ring-4 ring-white dark:ring-surface-dark overflow-hidden bg-white dark:bg-surface-dark">
                {profile.avatar_url ? (
                  <img src={profile.avatar_url} alt={profile.username} className="w-full h-full object-cover" />
                ) : (
                  <div className="w-full h-full flex items-center justify-center font-bold text-2xl sm:text-3xl uppercase text-gradient">
                    {profile.username[0]}
                  </div>
                )}
              </div>
            </div>
            <div className="min-w-0 sm:pb-1">
              <h1 className="text-lg sm:text-xl font-semibold tracking-tight text-neutral-900 dark:text-white flex flex-wrap items-center gap-2">
                <span className="break-all">{profile.username}</span>
                <span className="badge-brand badge uppercase">{profile.role}</span>
              </h1>
              {profile.bio && <p className="text-xs text-neutral-500 dark:text-neutral-400 mt-1 leading-relaxed max-w-prose">{profile.bio}</p>}
            </div>
          </div>
          <div className="grid grid-cols-3 gap-2 sm:gap-3 md:w-auto w-full">
            {[
              { key: 'assets', icon: ImageIcon, value: stats.public_assets ?? 0, label: t('userPage.publicAssets', { count: stats.public_assets ?? 0 }) },
              { key: 'albums', icon: FolderKanban, value: stats.public_albums ?? 0, label: t('userPage.publicAlbums', { count: stats.public_albums ?? 0 }) },
              { key: 'views', icon: Eye, value: stats.total_views ?? 0, label: t('userPage.views', { count: stats.total_views ?? 0 }) },
            ].map(({ key, icon: Icon, value, label }) => (
              <div key={key} className="well px-3 py-2.5 md:min-w-[7.5rem] min-w-0">
                <div className="text-base sm:text-lg font-semibold tabular-nums text-neutral-900 dark:text-white truncate">{fmt.number(value)}</div>
                <div className="flex items-center gap-1 text-3xs sm:text-2xs text-neutral-500 dark:text-neutral-400 truncate">
                  <Icon className="w-3 h-3 shrink-0" /> {label}
                </div>
              </div>
            ))}
          </div>
        </div>
      </header>

      {albums.length > 0 && (
        <section className="space-y-3">
          <div className="section-header">
            <h2 className="section-title"><Globe className="w-4 h-4 text-brand-500" /> {t('userPage.publicAlbumsTitle')}</h2>
          </div>
          <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-4 2xl:grid-cols-6 gap-3 sm:gap-4">
            {albums.map((al) => (
              <Link key={al.id} href={`/a/${al.slug}`} className="card card-hover overflow-hidden group">
                <div className="aspect-[4/3] bg-neutral-100 dark:bg-white/[0.04] overflow-hidden flex items-center justify-center">
                  {al.cover_url ? (
                    <img src={al.cover_url} alt={al.title} className="w-full h-full object-cover transition-transform duration-300 group-hover:scale-[1.03]" />
                  ) : (
                    <ImageIcon className="w-6 h-6 text-neutral-400 opacity-40" />
                  )}
                </div>
                <div className="p-3 text-xs">
                  <div className="font-medium truncate text-neutral-900 dark:text-neutral-100">{al.title}</div>
                  <div className="text-2xs text-neutral-400 mt-0.5 tabular-nums">{t('common.images', { count: al.asset_count })}</div>
                </div>
              </Link>
            ))}
          </div>
        </section>
      )}

      <section className="space-y-3">
        <div className="section-header">
          <h2 className="section-title">{t('userPage.publicWorks')}</h2>
        </div>
        {assets.length === 0 ? (
          <div className="empty-state text-xs">
            <ImageIcon className="w-7 h-7 opacity-40" />
            {t('userPage.empty')}
          </div>
        ) : (
          <JustifiedGrid assets={assets} onOpenLightbox={setActive} />
        )}
      </section>

      <Lightbox asset={active} assets={assets} onClose={() => setActive(null)} onSelect={setActive} />
    </div>
  );
}
