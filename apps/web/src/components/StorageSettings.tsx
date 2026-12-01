'use client';

import { useEffect, useState } from 'react';
import { Database, Loader2, Pencil, Plus, Save, Trash2 } from 'lucide-react';
import { api, type StorageProfile } from '@/lib/api';
import { useToast } from '@/context/ToastContext';
import { useT } from '@/i18n';

const emptyProfile = (): StorageProfile => ({
  id: 0, name: '', provider: 's3', endpoint: '', region: 'auto', bucket: '',
  access_key_id: '', secret_access_key: '', secret_key_set: false, public_url: '',
  is_active: true, is_default: false,
});

export function StorageSettings() {
  const { toast } = useToast();
  const t = useT();
  const [profiles, setProfiles] = useState<StorageProfile[]>([]);
  const [draft, setDraft] = useState<StorageProfile>(emptyProfile);
  const [threshold, setThreshold] = useState(5);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [result, setResult] = useState<{ ok: boolean; message: string } | null>(null);
  const [error, setError] = useState('');

  const load = async () => {
    setError('');
    try {
      const [p, s] = await Promise.all([api.adminStorageProfiles(), api.adminSettings()]);
      setProfiles(p.profiles);
      setThreshold(Number(s.storage.smart_route_threshold_mb || 5));
      setLoaded(true);
    } catch (e) { setError(e instanceof Error ? e.message : t('storageSettings.loadFailed')); }
  };
  useEffect(() => { void load(); }, []);
  const change = (patch: Partial<StorageProfile>) => { setDraft((d) => ({ ...d, ...patch })); setResult(null); };
  const perform = async (key: string, action: () => Promise<void>) => {
    if (busy) return;
    setBusy(key); setError('');
    try { await action(); }
    catch (e) { setError(e instanceof Error ? e.message : t('storageSettings.failed')); }
    finally { setBusy(null); }
  };
  const save = async (profile: StorageProfile) => {
    await api.adminSaveStorageProfile(profile);
    toast(t('storageSettings.saved'));
    await load();
  };
  const input = 'input min-w-0';
  const button = 'btn-secondary btn-sm';

  return <div className="space-y-5 text-xs">
    {error && <p role="alert" className="p-3 rounded-xl bg-rose-500/10 text-rose-600 dark:text-rose-400 ring-1 ring-inset ring-rose-500/20 break-words">{error}{!loaded && <button onClick={() => void load()} className="ml-3 underline underline-offset-2 font-medium">{t('storageSettings.reload')}</button>}</p>}
    {!loaded && !error && <p role="status" className="flex items-center gap-2 text-neutral-500"><Loader2 className="w-3.5 h-3.5 animate-spin" />{t('storageSettings.loading')}</p>}
    <section className="card card-pad space-y-4">
      <div className="flex items-start gap-3"><span className="icon-tile"><Database className="w-4 h-4" /></span><div className="min-w-0"><h2 className="section-title">{t('storageSettings.smartTitle')}</h2>
      <p className="section-desc mt-1">{t('storageSettings.smartDesc')}</p></div></div>
      <form onSubmit={(e) => { e.preventDefault(); void perform('threshold', async () => { await api.adminSaveSetting('storage', { smart_route_threshold_mb: threshold }); toast(t('storageSettings.thresholdSaved')); }); }} className="flex flex-wrap items-end gap-3">
        <div className="w-full sm:w-56"><label htmlFor="storage-threshold" className="label">{t('storageSettings.threshold')}</label><input id="storage-threshold" type="number" min={1} max={102400} step={1} required disabled={!loaded || !!busy} value={threshold} onChange={(e) => setThreshold(Number(e.target.value))} className={input} /></div>
        <button disabled={!loaded || !!busy} className={button}>{t('storageSettings.saveThreshold')}</button>
      </form>
    </section>
    <section className="card card-pad space-y-4">
      <div className="section-header flex-wrap"><h2 className="section-title">{t('storageSettings.profilesTitle')}</h2><button disabled={!!busy} className={button} onClick={() => { setDraft(emptyProfile()); setResult(null); setError(''); }}><Plus className="w-3.5 h-3.5" />{t('storageSettings.newProfile')}</button></div>
      <p className="section-desc">{t('storageSettings.profilesDesc')}</p>
      {loaded && profiles.length === 0 && <p className="empty-state py-8 sm:py-10">{t('storageSettings.empty')}</p>}
      <div className="space-y-3">{profiles.map((p) => <div key={p.id} className="p-4 well space-y-3">
        <div className="flex flex-wrap items-center gap-2"><span className="font-semibold text-sm break-all">{p.name}</span><span className="badge uppercase">{p.provider}</span><span className={`badge ${p.is_active ? 'badge-success' : ''}`}>{p.is_active ? t('storageSettings.active') : t('storageSettings.inactive')}</span>{p.is_default && <span className="badge badge-brand">{t('storageSettings.defaultBadge')}</span>}</div>
        <p className="text-2xs text-neutral-500 break-all font-mono">{p.bucket} · {p.region} · {p.endpoint || t('storageSettings.awsDefaultEndpoint')}</p>
        <div className="flex flex-wrap gap-2">
          <button disabled={!!busy} className={button} onClick={() => { setDraft({ ...p, secret_access_key: '' }); setResult(null); setError(''); }}><Pencil className="w-3 h-3" />{t('common.edit')}</button>
          <button disabled={!!busy} className={button} onClick={() => void perform(`active-${p.id}`, async () => { if (p.is_active && p.is_default && !window.confirm(t('storageSettings.confirmDeactivateDefault'))) return; await save({ ...p, is_active: !p.is_active, is_default: false }); })}>{p.is_active ? t('storageSettings.deactivate') : t('storageSettings.activate')}</button>
          <button disabled={!!busy || !p.is_active} className={button} onClick={() => void perform(`default-${p.id}`, () => save({ ...p, is_default: !p.is_default }))}>{p.is_default ? t('storageSettings.unsetDefault') : t('storageSettings.setDefault')}</button>
          <button disabled={!!busy} className="btn-danger btn-sm" onClick={() => void perform(`delete-${p.id}`, async () => { if (!window.confirm(t('storageSettings.confirmDelete', { name: p.name }))) return; await api.adminDeleteStorageProfile(p.id); if (draft.id === p.id) setDraft(emptyProfile()); await load(); toast(t('storageSettings.deleted')); })}><Trash2 className="w-3 h-3" />{t('common.delete')}</button>
        </div>
      </div>)}</div>
    </section>
    <form className="card card-pad space-y-5" onSubmit={(e) => { e.preventDefault(); void perform('save', async () => { await save(draft); setDraft(emptyProfile()); setResult(null); }); }}>
      <h2 className="section-title">{draft.id ? t('storageSettings.editTitle', { name: draft.name }) : t('storageSettings.createTitle')}</h2>
      <fieldset disabled={!!busy || !loaded} className="grid grid-cols-1 sm:grid-cols-2 gap-4 disabled:opacity-60">
        <div><label htmlFor="storage-name" className="label">{t('storageSettings.name')}</label><input id="storage-name" required disabled={draft.id > 0} maxLength={16} pattern="[a-z][a-z0-9_-]{0,15}" placeholder={t('storageSettings.namePlaceholder')} value={draft.name} onChange={(e) => change({ name: e.target.value })} className={input} /><p className="hint">{t('storageSettings.nameHint')}</p></div>
        <div><label htmlFor="storage-provider" className="label">{t('storageSettings.provider')}</label><select id="storage-provider" value={draft.provider} onChange={(e) => change({ provider: e.target.value })} className={input}>{[['s3',t('storageSettings.providerS3')],['r2','Cloudflare R2'],['oss',t('storageSettings.providerOss')],['cos',t('storageSettings.providerCos')],['minio','MinIO'],['b2','Backblaze B2']].map(([v,l]) => <option key={v} value={v}>{l}</option>)}</select></div>
        <div><label htmlFor="storage-endpoint" className="label">Endpoint</label><input id="storage-endpoint" type="url" value={draft.endpoint} onChange={(e) => change({ endpoint: e.target.value })} placeholder="https://s3.example.com" className={input} /><p className="hint">{t('storageSettings.endpointHint')}</p></div>
        <div><label htmlFor="storage-region" className="label">Region</label><input id="storage-region" required maxLength={64} value={draft.region} onChange={(e) => change({ region: e.target.value })} placeholder="auto / us-east-1" className={input} /></div>
        <div><label htmlFor="storage-bucket" className="label">{t('storageSettings.bucket')}</label><input id="storage-bucket" required maxLength={128} value={draft.bucket} onChange={(e) => change({ bucket: e.target.value })} className={input} /></div>
        <div><label htmlFor="storage-access-key" className="label">Access Key ID</label><input id="storage-access-key" required autoComplete="off" value={draft.access_key_id} onChange={(e) => change({ access_key_id: e.target.value })} className={input} /></div>
        <div><label htmlFor="storage-secret" className="label">Secret Access Key</label><input id="storage-secret" type="password" autoComplete="new-password" value={draft.secret_access_key || ''} onChange={(e) => change({ secret_access_key: e.target.value })} placeholder={draft.secret_key_set ? t('storageSettings.secretPlaceholderSet') : t('storageSettings.secretPlaceholder')} className={input} /></div>
        <div><label htmlFor="storage-public-url" className="label">{t('storageSettings.publicUrl')}</label><input id="storage-public-url" type="url" value={draft.public_url} onChange={(e) => change({ public_url: e.target.value })} placeholder="https://cdn.example.com" className={input} /></div>
        <label className="flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well cursor-pointer"><input type="checkbox" checked={draft.is_active} onChange={(e) => change({ is_active: e.target.checked, ...(!e.target.checked ? { is_default: false } : {}) })} />{t('storageSettings.enableProfile')}</label>
        <label className="flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well cursor-pointer"><input type="checkbox" checked={draft.is_default} onChange={(e) => change({ is_default: e.target.checked, ...(e.target.checked ? { is_active: true } : {}) })} />{t('storageSettings.setDefaultProfile')}</label>
        <div className="sm:col-span-2 flex flex-wrap gap-2 pt-1">
          <button className="btn-primary"><Save className="w-3.5 h-3.5" />{t('storageSettings.saveProfile')}</button>
          <button type="button" className="btn-secondary" onClick={() => void perform('test', async () => { setResult(null); const r = await api.adminTestStorageProfile(draft); setResult({ ok: true, message: t('storageSettings.testPassed', { ms: r.elapsed_ms }) }); })}>{busy === 'test' && <Loader2 className="w-3.5 h-3.5 animate-spin" />}{t('storageSettings.test')}</button>
        </div>
      </fieldset>
      <p className="hint">{t('storageSettings.testHint')}</p>
      {result && <p role="status" className="p-3 rounded-xl bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 ring-1 ring-inset ring-emerald-500/20">{result.message}</p>}
    </form>
  </div>;
}
