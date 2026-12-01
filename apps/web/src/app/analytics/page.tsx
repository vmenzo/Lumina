'use client';

import React, { useEffect, useState } from 'react';
import { BarChart3, Eye, Image as ImageIcon, FolderKanban, HardDrive, TrendingUp } from 'lucide-react';
import { api, formatBytes, type AnalyticsTrendPoint, type MimeBreakdown } from '@/lib/api';
import type { Asset } from '@/types';
import { Protected } from '@/components/AppShell';
import { useAuth } from '@/context/AuthContext';
import { useToast } from '@/context/ToastContext';
import { useI18n } from '@/i18n';

function AnalyticsContent() {
  const { user } = useAuth();
  const { toast } = useToast();
  const { t, fmt } = useI18n();
  const [summary, setSummary] = useState<Record<string, number>>({});
  const [mimes, setMimes] = useState<MimeBreakdown[]>([]);
  const [trend, setTrend] = useState<AnalyticsTrendPoint[]>([]);
  const [topAssets, setTopAssets] = useState<Asset[]>([]);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    api
      .myAnalytics()
      .then((res) => {
        setSummary(res.summary || {});
        setMimes(res.mime_breakdown || []);
        setTrend(res.trend || []);
        setTopAssets(res.top_assets || []);
      })
      .catch((e) => toast(e.message || t('analytics.loadFailed'), 'error'))
      .finally(() => setLoading(false));
  }, [toast]);

  const maxViews = Math.max(1, ...trend.map((p) => p.views));
  const maxUploads = Math.max(1, ...trend.map((p) => p.uploads));
  const totalBytes = (summary.local_bytes || 0) + (summary.r2_bytes || 0);
  const quotaPct = user && user.storage_quota_bytes > 0 ? Math.min(100, Math.round((user.storage_used_bytes / user.storage_quota_bytes) * 100)) : 0;

  return (
    <div className="page">
      <div className="page-header">
        <div className="flex items-center gap-3">
          <span className="icon-tile w-10 h-10"><BarChart3 className="w-5 h-5" /></span>
          <div>
            <h1 className="page-title">{t('nav.analytics')}</h1>
            <p className="page-subtitle !mt-0.5">{t('analytics.subtitle')}</p>
          </div>
        </div>
      </div>

      {loading ? (
        <div className="grid grid-cols-2 lg:grid-cols-4 gap-3 sm:gap-4">
          {Array.from({ length: 4 }).map((_, i) => (
            <div key={i} className="skeleton h-[6.5rem] rounded-card" />
          ))}
        </div>
      ) : (
        <>
          {/* Summary Cards */}
          <div className="grid grid-cols-2 lg:grid-cols-4 gap-3 sm:gap-4">
            {[
              { label: t('analytics.totalAssets'), val: fmt.number(summary.total_assets ?? 0), icon: ImageIcon },
              { label: t('analytics.totalViews'), val: fmt.number(summary.total_views ?? 0), icon: Eye },
              { label: t('analytics.totalAlbums'), val: fmt.number(summary.total_albums ?? 0), icon: FolderKanban },
              { label: t('analytics.totalStorage'), val: formatBytes(totalBytes), icon: HardDrive },
            ].map((c) => (
              <div key={c.label} className="card card-pad min-w-0">
                <div className="flex items-start justify-between gap-2">
                  <span className="text-2xs font-medium text-neutral-500 dark:text-neutral-400 leading-snug">{c.label}</span>
                  <span className="icon-tile w-7 h-7 rounded-lg"><c.icon className="w-3.5 h-3.5" /></span>
                </div>
                <div className="text-xl sm:text-2xl font-semibold font-mono mt-2 tabular-nums tracking-tight truncate text-neutral-900 dark:text-white">{c.val}</div>
              </div>
            ))}
          </div>

          {/* Quota & Dual-Engine Storage Bar */}
          {user && (
            <div className="card card-pad space-y-3 text-xs">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="section-title"><HardDrive className="w-4 h-4 text-brand-500" /> {t('analytics.storage')}</span>
                <span className="font-mono text-neutral-500 dark:text-neutral-400 tabular-nums">
                  {formatBytes(user.storage_used_bytes)} / {formatBytes(user.storage_quota_bytes)} ({quotaPct}%)
                </span>
              </div>
              <div className="progress-track h-2.5">
                <div className="progress-bar" style={{ width: `${quotaPct}%` }} />
              </div>
              <div className="grid grid-cols-1 min-[420px]:grid-cols-3 gap-2 pt-1 text-2xs text-neutral-500">
                <div className="well px-3 py-2">Local NVMe<strong className="block mt-0.5 font-mono text-xs text-neutral-800 dark:text-neutral-200">{formatBytes(summary.local_bytes || 0)}</strong></div>
                <div className="well px-3 py-2">Cloudflare R2<strong className="block mt-0.5 font-mono text-xs text-neutral-800 dark:text-neutral-200">{formatBytes(summary.r2_bytes || 0)}</strong></div>
                <div className="well px-3 py-2">{t('analytics.trashPending')}<strong className="block mt-0.5 font-mono text-xs text-neutral-800 dark:text-neutral-200">{t('common.imagesShort', { count: summary.trash_count || 0 })}</strong></div>
              </div>
            </div>
          )}

          {/* 14-Day Trend Chart */}
          <div className="card card-pad space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
              <span className="section-title"><TrendingUp className="w-4 h-4 text-brand-500" /> {t('analytics.trendTitle')}</span>
              <div className="flex items-center gap-3 text-2xs text-neutral-500 dark:text-neutral-400">
                <span className="flex items-center gap-1.5"><span className="w-2.5 h-2.5 rounded-sm bg-brand-500 inline-block" /> {t('analytics.views')}</span>
                <span className="flex items-center gap-1.5"><span className="w-2.5 h-2.5 rounded-sm bg-emerald-500 inline-block" /> {t('analytics.uploads')}</span>
              </div>
            </div>
            <div className="flex items-end justify-between gap-1 sm:gap-2 h-44 sm:h-52 pt-4 overflow-x-auto no-scrollbar border-b border-black/[0.06] dark:border-white/[0.07]">
              {trend.map((pt) => (
                <div key={pt.date} className="flex-1 min-w-[18px] flex flex-col items-center gap-1.5 h-full justify-end group">
                  <div className="w-full flex items-end justify-center gap-0.5 flex-1 rounded-md group-hover:bg-black/[0.025] dark:group-hover:bg-white/[0.03] transition-colors">
                    <div
                      title={t('analytics.viewsTooltip', { date: pt.date, count: pt.views })}
                      style={{ height: `${Math.max(4, Math.round((pt.views / maxViews) * 100))}%` }}
                      className="w-2 sm:w-2.5 rounded-t-sm bg-brand-500/90 dark:bg-brand-400/90 transition-all"
                    />
                    <div
                      title={t('analytics.uploadsTooltip', { date: pt.date, count: pt.uploads })}
                      style={{ height: `${Math.max(4, Math.round((pt.uploads / maxUploads) * 100))}%` }}
                      className="w-2 sm:w-2.5 rounded-t-sm bg-emerald-500/85 transition-all"
                    />
                  </div>
                  <span className="text-[9px] font-mono text-neutral-400 pb-1">{pt.date.slice(3)}</span>
                </div>
              ))}
            </div>
          </div>

          <div className="grid grid-cols-1 lg:grid-cols-2 gap-4 sm:gap-6">
            {/* Format Breakdown */}
            <div className="card card-pad space-y-4 text-xs">
              <div className="section-title">{t('analytics.formatBreakdown')}</div>
              {mimes.length === 0 ? (
                <div className="text-neutral-400 py-8 text-center">{t('analytics.noData')}</div>
              ) : (
                <div className="space-y-3.5">
                  {mimes.map((m) => {
                    const pct = totalBytes > 0 ? Math.max(4, Math.round((m.bytes / totalBytes) * 100)) : 10;
                    return (
                      <div key={m.mime} className="space-y-1.5">
                        <div className="flex items-center justify-between gap-2 min-w-0">
                          <span className="font-mono text-neutral-700 dark:text-neutral-200 truncate">{m.mime}</span>
                          <span className="font-mono text-neutral-400 tabular-nums shrink-0">
                            {t('common.imagesShort', { count: m.count })} · {formatBytes(m.bytes)}
                          </span>
                        </div>
                        <div className="progress-track">
                          <div className="progress-bar" style={{ width: `${pct}%` }} />
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            {/* Top 5 Popular Images */}
            <div className="card card-pad space-y-3 text-xs">
              <div className="section-title">{t('analytics.topAssets')}</div>
              {topAssets.length === 0 ? (
                <div className="text-neutral-400 py-8 text-center">{t('analytics.noImages')}</div>
              ) : (
                <div className="space-y-1">
                  {topAssets.map((a, i) => (
                    <a
                      key={a.id}
                      href={a.share_url}
                      target="_blank"
                      rel="noreferrer"
                      className="flex items-center justify-between gap-3 p-2 -mx-2 rounded-xl hover:bg-black/[0.03] dark:hover:bg-white/[0.05] transition-colors"
                    >
                      <div className="flex items-center gap-3 min-w-0">
                        <span className={`w-5 text-center font-mono text-2xs font-semibold shrink-0 ${i === 0 ? 'text-brand-500' : 'text-neutral-400'}`}>{i + 1}</span>
                        <img src={a.thumb_url || a.direct_url} alt={a.original_name} className="w-10 h-10 rounded-lg object-cover shrink-0 border border-black/[0.05] dark:border-white/[0.06]" />
                        <div className="min-w-0">
                          <div className="font-medium truncate text-neutral-800 dark:text-neutral-100">{a.original_name}</div>
                          <div className="text-3xs text-neutral-400 font-mono">{formatBytes(a.size_bytes)}</div>
                        </div>
                      </div>
                      <span className="badge font-mono tabular-nums shrink-0">
                        <Eye className="w-3 h-3" /> {a.view_count}
                      </span>
                    </a>
                  ))}
                </div>
              )}
            </div>
          </div>
        </>
      )}
    </div>
  );
}

export default function AnalyticsPage() {
  return (
    <Protected>
      <AnalyticsContent />
    </Protected>
  );
}
