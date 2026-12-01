'use client';

import { useEffect, useState } from 'react';
import { Loader2, Save, Sparkles } from 'lucide-react';
import { api, type AISettings as Settings, type AISettingsUpdate } from '@/lib/api';
import { useToast } from '@/context/ToastContext';
import { useT } from '@/i18n';

export function AISettings() {
  const { toast } = useToast();
  const t = useT();
  const [settings, setSettings] = useState<Settings | null>(null);
  const [apiKey, setAPIKey] = useState('');
  const [clearKey, setClearKey] = useState(false);
  const [busy, setBusy] = useState<'save' | 'test' | null>(null);
  const [loadError, setLoadError] = useState('');
  const [result, setResult] = useState<{ ok: boolean; message: string } | null>(null);

  const load = async () => {
    setLoadError('');
    try {
      setSettings(await api.adminAISettings());
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : t('aiSettings.loadFailed'));
    }
  };

  useEffect(() => { void load(); }, []);

  const change = (patch: Partial<Settings>) => {
    setSettings((current) => current ? { ...current, ...patch } : current);
    setResult(null);
  };

  const submit = async (action: 'save' | 'test') => {
    if (!settings || busy) return;
    setBusy(action);
    setResult(null);
    const payload: AISettingsUpdate = {
      enabled: settings.enabled,
      api_base: settings.api_base.trim(),
      model: settings.model.trim(),
      ...(apiKey.trim() ? { api_key: apiKey.trim() } : {}),
      clear_api_key: clearKey,
    };
    try {
      if (action === 'save') {
        setSettings(await api.adminSaveAISettings(payload));
        setAPIKey('');
        setClearKey(false);
        toast(t('aiSettings.saved'));
      } else {
        const test = await api.adminTestAI(payload);
        setResult({ ok: true, message: t('aiSettings.testPassed', { model: test.model, ms: test.elapsed_ms }) });
      }
    } catch (e) {
      const message = e instanceof Error ? e.message : t('aiSettings.failedRetry');
      setResult({ ok: false, message });
    } finally {
      setBusy(null);
    }
  };

  if (!settings) {
    return (
      <div className="card card-pad text-xs text-neutral-500" role="status">
        {loadError ? <><p>{loadError}</p><button type="button" onClick={() => void load()} className="btn-secondary btn-sm mt-3">{t('aiSettings.reload')}</button></> : t('aiSettings.loading')}
      </div>
    );
  }

  const inputClass = 'input min-w-0';

  return (
    <form
      onSubmit={(e) => { e.preventDefault(); void submit('save'); }}
      className="max-w-3xl card card-pad text-xs space-y-5"
    >
      <div className="flex items-start gap-3">
        <span className="icon-tile"><Sparkles className="w-4 h-4" /></span>
        <div className="min-w-0">
        <h2 className="section-title">{t('aiSettings.title')}</h2>
        <p className="section-desc mt-1">{t('aiSettings.desc')}</p>
        </div>
      </div>
      <fieldset disabled={busy !== null} className="space-y-4 disabled:opacity-70">
        <label className="flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well cursor-pointer">
          <input type="checkbox" checked={settings.enabled} onChange={(e) => change({ enabled: e.target.checked })} />
          {t('aiSettings.enable')}
        </label>
        <p className="hint -mt-2">{t('aiSettings.enableHint')}</p>
        <div>
          <label htmlFor="ai-api-base" className="label">{t('aiSettings.apiBase')}</label>
          <input id="ai-api-base" type="url" required value={settings.api_base} onChange={(e) => change({ api_base: e.target.value })} placeholder="https://api.openai.com/v1" className={inputClass} />
          <p className="hint">{t('aiSettings.apiBaseHint')}</p>
        </div>
        <div>
          <label htmlFor="ai-model" className="label">{t('aiSettings.model')}</label>
          <input id="ai-model" required maxLength={256} value={settings.model} onChange={(e) => change({ model: e.target.value })} placeholder={t('aiSettings.modelPlaceholder')} className={inputClass} />
        </div>
        <div>
          <label htmlFor="ai-api-key" className="label">{t('aiSettings.apiKey')}</label>
          <input
            id="ai-api-key" type="password" autoComplete="new-password" spellCheck={false} maxLength={4096}
            disabled={clearKey} value={apiKey}
            onChange={(e) => { setAPIKey(e.target.value); setResult(null); }}
            placeholder={settings.api_key_set ? t('aiSettings.apiKeyPlaceholderSet') : t('aiSettings.apiKeyPlaceholder')}
            className={inputClass}
          />
          <p className="hint">{t('aiSettings.apiKeyHint')}</p>
          {settings.api_key_set && <label className="flex items-center gap-2.5 mt-3 min-h-[2.5rem] px-3.5 well cursor-pointer">
            <input type="checkbox" checked={clearKey} onChange={(e) => { setClearKey(e.target.checked); setAPIKey(''); setResult(null); }} />
            {t('aiSettings.clearKey')}
          </label>}
        </div>
        <div className="flex flex-wrap gap-2 pt-1">
          <button type="submit" className="btn-primary">
            {busy === 'save' ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />} {t('aiSettings.save')}
          </button>
          <button type="button" onClick={() => void submit('test')} className="btn-secondary">
            {busy === 'test' && <Loader2 className="w-3.5 h-3.5 animate-spin" />}{busy === 'test' ? t('aiSettings.testing') : t('aiSettings.test')}
          </button>
        </div>
      </fieldset>
      <p className="hint">{t('aiSettings.testHint')}</p>
      {result && <p role="status" aria-live="polite" className={`p-3 rounded-xl leading-relaxed break-words ${result.ok ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 ring-1 ring-inset ring-emerald-500/20' : 'bg-rose-500/10 text-rose-700 dark:text-rose-400 ring-1 ring-inset ring-rose-500/20'}`}>{result.message}</p>}
    </form>
  );
}
