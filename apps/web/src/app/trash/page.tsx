'use client';

import React, { useEffect, useState } from 'react';
import { RotateCcw, Trash2, AlertTriangle } from 'lucide-react';
import { api, formatBytes } from '@/lib/api';
import type { Asset } from '@/types';
import { Protected } from '@/components/AppShell';
import { useToast } from '@/context/ToastContext';
import { useT } from '@/i18n';

function TrashContent() {
  const { toast } = useToast();
  const t = useT();
  const [assets, setAssets] = useState<Asset[]>([]);
  const [busy, setBusy] = useState(false);

  const load = () => api.listAssets({ trash: 'true' }).then((r) => setAssets(r.assets || []));
  useEffect(() => {
    load();
  }, []);

  const restore = async (id: number) => {
    try {
      await api.restoreAsset(id);
      toast(t('trash.restored'));
      load();
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('trash.restoreFailed'), 'error');
    }
  };

  const destroy = async (id: number) => {
    if (!window.confirm(t('trash.confirmDelete'))) return;
    try {
      await api.deleteAsset(id, true);
      toast(t('trash.deleted'));
      load();
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('common.deleteFailed'), 'error');
    }
  };

  const restoreAll = async () => {
    if (assets.length === 0) return;
    setBusy(true);
    try {
      const res = await api.batchAssets({ ids: assets.map((a) => a.id), action: 'restore' });
      toast(t('trash.restoredAll', { count: res.processed }));
      load();
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('trash.restoreFailed'), 'error');
    } finally {
      setBusy(false);
    }
  };

  const emptyAll = async () => {
    if (assets.length === 0) return;
    if (!window.confirm(t('trash.confirmEmpty', { count: assets.length }))) return;
    setBusy(true);
    try {
      const res = await api.emptyTrash();
      toast(t('trash.emptied', { count: res.deleted, size: formatBytes(res.freed_bytes) }));
      load();
    } catch (e: unknown) {
      toast(e instanceof Error ? e.message : t('trash.emptyFailed'), 'error');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="page page-wide max-w-[1440px]">
      <div className="page-header">
        <div>
          <h1 className="page-title">{t('nav.trash')}</h1>
          <p className="page-subtitle">{t('trash.subtitle')}</p>
        </div>

        {assets.length > 0 && (
          <div className="grid grid-cols-2 sm:flex sm:items-center gap-2">
            <button disabled={busy} onClick={restoreAll} className="btn-secondary">
              <RotateCcw className="w-3.5 h-3.5" /> {t('trash.restoreAll', { count: assets.length })}
            </button>
            <button disabled={busy} onClick={emptyAll} className="btn-danger-solid">
              <AlertTriangle className="w-3.5 h-3.5" /> {t('trash.emptyTrash')}
            </button>
          </div>
        )}
      </div>

      {assets.length === 0 ? (
        <div className="empty-state">
          <span className="icon-tile w-12 h-12 rounded-2xl"><Trash2 className="w-6 h-6" /></span>
          <span className="text-sm font-medium text-neutral-800 dark:text-neutral-100">{t('trash.empty')}</span>
        </div>
      ) : (
        <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5 2xl:grid-cols-6 gap-3 sm:gap-4">
          {assets.map((a) => (
            <div key={a.id} className="card overflow-hidden flex flex-col group">
              <div className="relative aspect-square bg-black/[0.03] dark:bg-white/[0.03]">
                <img
                  src={a.thumb_url || a.direct_url}
                  alt={a.original_name}
                  className="w-full h-full object-cover opacity-75 grayscale-[35%] group-hover:opacity-100 group-hover:grayscale-0 transition duration-300"
                />
              </div>
              <div className="p-2.5 sm:p-3 space-y-2 text-xs flex-1 flex flex-col">
                <div className="min-w-0">
                  <div className="font-medium truncate text-neutral-800 dark:text-neutral-100">{a.original_name}</div>
                  <div className="text-2xs text-neutral-400 tabular-nums font-mono mt-0.5">{formatBytes(a.size_bytes)}</div>
                </div>
                <div className="mt-auto flex gap-1.5">
                  <button onClick={() => restore(a.id)} className="btn-secondary btn-sm flex-1 px-2">
                    <RotateCcw className="w-3.5 h-3.5" /> {t('trash.restore')}
                  </button>
                  <button
                    onClick={() => destroy(a.id)}
                    className="btn-danger btn-sm px-0 w-9 shrink-0"
                    title={t('trash.deleteForever')}
                    aria-label={t('trash.deleteForever')}
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export default function RecycleBinPage() {
  return (
    <Protected>
      <TrashContent />
    </Protected>
  );
}
