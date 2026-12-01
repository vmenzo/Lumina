'use client';

import { useEffect, useState } from 'react';
import { Loader2, Mail, Save, Send } from 'lucide-react';
import { api, type SMTPSettings as Settings, type SMTPSettingsUpdate } from '@/lib/api';
import { useToast } from '@/context/ToastContext';
import { useT } from '@/i18n';

export function SMTPSettings() {
  const { toast } = useToast();
  const t = useT();
  const [settings, setSettings] = useState<Settings | null>(null);
  const [password, setPassword] = useState('');
  const [clearPassword, setClearPassword] = useState(false);
  const [to, setTo] = useState('');
  const [busy, setBusy] = useState<'save' | 'test' | null>(null);
  const [loadError, setLoadError] = useState('');
  const [result, setResult] = useState<{ ok: boolean; message: string } | null>(null);

  const load = async () => {
    setLoadError('');
    try { setSettings(await api.adminMailSettings()); }
    catch (e) { setLoadError(e instanceof Error ? e.message : t('smtp.loadFailed')); }
  };
  useEffect(() => { void load(); }, []);

  const change = (patch: Partial<Settings>) => {
    setSettings((current) => current ? { ...current, ...patch } : current);
    setResult(null);
  };

  const submit = async (action: 'save' | 'test') => {
    if (!settings || busy) return;
    if (action === 'test' && !to.trim()) {
      setResult({ ok: false, message: t('smtp.testToRequired') });
      return;
    }
    setBusy(action);
    setResult(null);
    const payload: SMTPSettingsUpdate = {
      enabled: settings.enabled, host: settings.host.trim(), port: settings.port,
      encryption: settings.encryption, username: settings.username.trim(), from: settings.from.trim(),
      ...(password !== '' ? { password } : {}), clear_password: clearPassword,
    };
    try {
      if (action === 'save') {
        setSettings(await api.adminSaveMailSettings(payload));
        setPassword('');
        setClearPassword(false);
        toast(t('smtp.saved'));
      } else {
        const test = await api.adminTestMail({ ...payload, to: to.trim() });
        setResult({ ok: true, message: t('smtp.testPassed', { to: test.to, ms: test.elapsed_ms }) });
      }
    } catch (e) {
      setResult({ ok: false, message: e instanceof Error ? e.message : t('smtp.failedRetry') });
    } finally { setBusy(null); }
  };

  if (!settings) return (
    <div className="card card-pad text-xs text-neutral-500" role="status">
      {loadError ? <><p>{loadError}</p><button type="button" onClick={() => void load()} className="btn-secondary btn-sm mt-3">{t('smtp.reload')}</button></> : t('smtp.loading')}
    </div>
  );

  const inputClass = 'input min-w-0';
  return (
    <form onSubmit={(e) => { e.preventDefault(); void submit('save'); }} className="max-w-3xl card card-pad text-xs space-y-5">
      <div className="flex items-start gap-3">
        <span className="icon-tile"><Mail className="w-4 h-4" /></span>
        <div className="min-w-0">
        <h2 className="section-title">{t('smtp.title')}</h2>
        <p className="section-desc mt-1">{t('smtp.desc')}</p>
        </div>
      </div>
      <fieldset disabled={busy !== null} className="space-y-4 disabled:opacity-70">
        <label className="flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well cursor-pointer"><input type="checkbox" checked={settings.enabled} onChange={(e) => change({ enabled: e.target.checked })} />{t('smtp.enable')}</label>
        <p className="hint -mt-2">{t('smtp.enableHint')}</p>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <div className="sm:col-span-2 min-w-0">
            <label htmlFor="smtp-host" className="label">{t('smtp.host')}</label>
            <input id="smtp-host" value={settings.host} onChange={(e) => change({ host: e.target.value })} placeholder="smtp.example.com" maxLength={253} className={inputClass} />
          </div>
          <div>
            <label htmlFor="smtp-port" className="label">{t('smtp.port')}</label>
            <input id="smtp-port" type="number" min={1} max={65535} required value={settings.port || ''} onChange={(e) => change({ port: Number(e.target.value) })} className={inputClass} />
          </div>
        </div>
        <p className="hint -mt-2">{t('smtp.hostHint')}</p>
        <div>
          <label htmlFor="smtp-encryption" className="label">{t('smtp.encryption')}</label>
          <select id="smtp-encryption" value={settings.encryption} onChange={(e) => change({ encryption: e.target.value as Settings['encryption'] })} className={inputClass}>
            <option value="auto">{t('smtp.encAuto')}</option>
            <option value="tls">{t('smtp.encTls')}</option>
            <option value="starttls">{t('smtp.encStarttls')}</option>
            <option value="none">{t('smtp.encNone')}</option>
          </select>
        </div>
        <div>
          <label htmlFor="smtp-username" className="label">{t('smtp.username')}</label>
          <input id="smtp-username" autoComplete="off" value={settings.username} onChange={(e) => change({ username: e.target.value })} placeholder={t('smtp.usernamePlaceholder')} maxLength={320} className={inputClass} />
        </div>
        <div>
          <label htmlFor="smtp-password" className="label">{t('smtp.password')}</label>
          <input id="smtp-password" type="password" autoComplete="new-password" spellCheck={false} disabled={clearPassword} value={password} maxLength={4096}
            onChange={(e) => { setPassword(e.target.value); setResult(null); }}
            placeholder={settings.password_set ? t('smtp.passwordPlaceholderSet') : t('smtp.passwordPlaceholder')} className={inputClass} />
          <p className="hint">{t('smtp.passwordHint')}</p>
          {settings.password_set && <label className="flex items-center gap-2.5 mt-3 min-h-[2.5rem] px-3.5 well cursor-pointer">
            <input type="checkbox" checked={clearPassword} onChange={(e) => { setClearPassword(e.target.checked); setPassword(''); setResult(null); }} />{t('smtp.clearPassword')}
          </label>}
        </div>
        <div>
          <label htmlFor="smtp-from" className="label">{t('smtp.from')}</label>
          <input id="smtp-from" type="email" value={settings.from} onChange={(e) => change({ from: e.target.value })} placeholder={t('smtp.fromPlaceholder')} maxLength={254} className={inputClass} />
          <p className="hint">{t('smtp.fromHint')}</p>
        </div>
        <button type="submit" className="btn-primary">
          {busy === 'save' ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}{t('smtp.save')}
        </button>
        <div className="divider pt-5 space-y-3">
          <label htmlFor="smtp-to" className="label mb-0">{t('smtp.testTo')}</label>
          <input id="smtp-to" type="email" value={to} onChange={(e) => { setTo(e.target.value); setResult(null); }} placeholder={t('smtp.testToPlaceholder')} maxLength={254} className={inputClass} />
          <button type="button" onClick={() => void submit('test')} className="btn-secondary">
            {busy === 'test' ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Send className="w-3.5 h-3.5" />}{busy === 'test' ? t('smtp.sending') : t('smtp.sendTest')}
          </button>
          <p className="hint">{t('smtp.testHint')}</p>
        </div>
      </fieldset>
      {result && <p role="status" aria-live="polite" className={`p-3 rounded-xl leading-relaxed break-words ${result.ok ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 ring-1 ring-inset ring-emerald-500/20' : 'bg-rose-500/10 text-rose-700 dark:text-rose-400 ring-1 ring-inset ring-rose-500/20'}`}>{result.message}</p>}
    </form>
  );
}
