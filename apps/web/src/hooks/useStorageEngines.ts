'use client';

import { useEffect, useState } from 'react';
import { api, type StorageEngineOption } from '@/lib/api';
import { t } from '@/i18n';

export function useStorageEngines(active = true) {
  const [engines, setEngines] = useState<StorageEngineOption[]>([]);
  const [error, setError] = useState('');
  useEffect(() => {
    if (!active) return;
    let disposed = false;
    api.storageOptions().then((r) => {
      if (!disposed) { setEngines(r.engines); setError(''); }
    }).catch((e) => { if (!disposed) setError(e instanceof Error ? e.message : t('storage.loadFailed')); });
    return () => { disposed = true; };
  }, [active]);
  return { engines, error };
}

export function storageEngineLabel(name: string) {
  return name === 'local' ? t('storage.local') : name === 'r2' ? 'Cloudflare R2' : name;
}
