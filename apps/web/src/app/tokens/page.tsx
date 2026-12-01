'use client';

import React, { useEffect, useState } from 'react';
import * as Tabs from '@radix-ui/react-tabs';
import { KeyRound, Plus, Trash2, Copy, Terminal, Download, Shuffle, ExternalLink } from 'lucide-react';
import { api, copyToClipboard } from '@/lib/api';
import type { APIToken } from '@/types';
import { Protected } from '@/components/AppShell';
import { useToast } from '@/context/ToastContext';
import { useI18n } from '@/i18n';

function TokensContent() {
  const { toast } = useToast();
  const { t, rich } = useI18n();
  const [tokens, setTokens] = useState<APIToken[]>([]);
  const [name, setName] = useState('');
  const [expireDays, setExpireDays] = useState(0);
  const [plainToken, setPlainToken] = useState<string | null>(null);
  const [clientTab, setClientTab] = useState('picgo');
  const [randomAlbum, setRandomAlbum] = useState('');
  const [randomTag, setRandomTag] = useState('');

  const load = () => api.listTokens().then((r) => setTokens(r.tokens || []));
  useEffect(() => {
    load();
  }, []);

  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return;
    try {
      const res = await api.createToken(name.trim(), ['upload', 'read'], expireDays);
      setPlainToken(res.plain_token);
      setName('');
      toast(t('tokens.created'));
      load();
    } catch (err: unknown) {
      toast(err instanceof Error ? err.message : t('tokens.createFailed'), 'error');
    }
  };

  const origin = typeof window !== 'undefined' ? window.location.origin : 'https://your-domain.com';
  const tokStr = plainToken || t('tokens.tokenPlaceholder');

  const picgoConfig = JSON.stringify(
    {
      url: `${origin}/api/v1/upload`,
      paramName: 'file',
      jsonPath: 'data.url',
      customHeader: JSON.stringify({ 'X-API-Token': tokStr }),
    },
    null,
    2
  );

  const lskyConfig = JSON.stringify(
    {
      version: 'V2',
      url: `${origin}/api/v1/lsky/upload`,
      token: `Bearer ${tokStr}`,
      
    },
    null,
    2
  );

  const sharexObj = {
    Version: '15.0.0',
    Name: 'Lumina',
    DestinationType: 'ImageUploader',
    RequestMethod: 'POST',
    RequestURL: `${origin}/api/v1/upload`,
    Headers: {
      'X-API-Token': tokStr,
    },
    Body: 'MultipartFormData',
    FileFormName: 'file',
    URL: '{json:data.url}',
    ThumbnailURL: '{json:data.asset.thumb_url}',
    DeletionURL: '',
  };
  const sharexConfig = JSON.stringify(sharexObj, null, 2);

  const curlSnippet = `curl -X POST "${origin}/api/v1/upload" \\
  -H "X-API-Token: ${tokStr}" \\
  -F "file=@/path/to/photo.png"`;

  const upicSnippet = `API URL: ${origin}/api/v1/upload
Method: POST
Field Name: file
Header: X-API-Token = ${tokStr}
URL Path: ["data", "url"]`;

  const downloadShareX = () => {
    const blob = new Blob([sharexConfig], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'lumina.sxcu';
    a.click();
    URL.revokeObjectURL(url);
    toast(t('tokens.sxcuExported'));
  };

  const randomParams = new URLSearchParams();
  if (randomAlbum.trim()) randomParams.set('album', randomAlbum.trim());
  if (randomTag.trim()) randomParams.set('tag', randomTag.trim());
  const randomUrl = `${origin}/api/v1/random${randomParams.toString() ? '?' + randomParams.toString() : ''}`;

  return (
    <div className="page max-w-5xl">
      <div className="page-header">
        <div>
          <h1 className="page-title">{t('tokens.title')}</h1>
          <p className="page-subtitle">{t('tokens.subtitle')}</p>
        </div>
      </div>

      <section className="space-y-3">
      <form onSubmit={create} className="card card-pad flex flex-col sm:flex-row sm:flex-wrap gap-2.5 sm:gap-3 text-xs">
        <input
          required
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={t('tokens.namePlaceholder')}
          className="input flex-1 sm:min-w-[200px]"
        />
        <select
          value={expireDays}
          onChange={(e) => setExpireDays(Number(e.target.value))}
          className="select sm:w-36"
        >
          <option value={0}>{t('tokens.neverExpires')}</option>
          <option value={30}>{t('tokens.days', { count: 30 })}</option>
          <option value={90}>{t('tokens.days', { count: 90 })}</option>
          <option value={365}>{t('tokens.days', { count: 365 })}</option>
        </select>
        <button type="submit" className="btn-primary">
          <Plus className="w-3.5 h-3.5" /> {t('tokens.createToken')}
        </button>
      </form>

      {plainToken && (
        <div className="p-4 rounded-card bg-emerald-500/10 ring-1 ring-inset ring-emerald-500/25 flex flex-col sm:flex-row sm:items-center justify-between gap-3 text-xs">
          <div className="min-w-0">
            <div className="font-medium text-emerald-700 dark:text-emerald-400">{t('tokens.saveNow')}</div>
            <div className="font-mono mt-1.5 break-all select-all text-neutral-900 dark:text-neutral-100">{plainToken}</div>
          </div>
          <button
            onClick={async () => {
              const ok = await copyToClipboard(plainToken);
              toast(ok ? t('tokens.tokenCopied') : t('common.copyFailed'), ok ? 'success' : 'error');
            }}
            className="btn btn-sm shrink-0 bg-emerald-600 hover:bg-emerald-500 text-white"
          >
            <Copy className="w-3.5 h-3.5" /> {t('common.copy')}
          </button>
        </div>
      )}

      {tokens.length > 0 && (
      <div className="card divide-y divide-black/[0.05] dark:divide-white/[0.06] overflow-hidden">
        {tokens.map((token) => (
          <div key={token.id} className="py-3 pl-4 pr-2 sm:pl-5 sm:pr-3 flex items-center justify-between gap-3 text-xs">
            <div className="flex items-center gap-3 min-w-0">
              <span className="icon-tile"><KeyRound className="w-4 h-4" /></span>
              <div className="min-w-0">
                <div className="font-medium truncate">{token.name}</div>
                <div className="text-2xs font-mono text-neutral-400 truncate">
                  {token.token_prefix}•••••••• · scopes: {token.scopes.join(', ')}
                </div>
              </div>
            </div>
            <button
              onClick={async () => {
                try {
                  await api.deleteToken(token.id);
                  toast(t('tokens.revoked'));
                  load();
                } catch (err: unknown) {
                  toast(err instanceof Error ? err.message : t('tokens.revokeFailed'), 'error');
                }
              }}
              aria-label={t('tokens.revoke')}
              title={t('tokens.revoke')}
              className="btn-icon hover:text-rose-500 hover:bg-rose-500/10 dark:hover:text-rose-400 dark:hover:bg-rose-500/10"
            >
              <Trash2 className="w-4 h-4" />
            </button>
          </div>
        ))}
      </div>
      )}
      </section>

      {/* Multi-Client Integration Hub */}
      <div className="card card-pad space-y-4 min-w-0">
        <div className="section-header flex-wrap text-xs">
          <span className="section-title"><Terminal className="w-4 h-4 text-brand-500" /> {t('tokens.clientsTitle')}</span>
          <button
            onClick={downloadShareX}
            className="btn-secondary btn-sm"
          >
            <Download className="w-3.5 h-3.5" /> {t('tokens.downloadShareX')}
          </button>
        </div>

        <Tabs.Root value={clientTab} onValueChange={setClientTab} className="space-y-3">
          <div className="-mx-4 px-4 sm:mx-0 sm:px-0 overflow-x-auto no-scrollbar">
          <Tabs.List aria-label={t('tokens.clientsAria')} className="seg flex w-max sm:w-auto sm:flex-wrap">
            {[
              { id: 'picgo', label: 'PicGo / PicList / Typora' },
              { id: 'lsky', label: t('tokens.lskyTab') },
              { id: 'sharex', label: 'ShareX (.sxcu)' },
              { id: 'upic', label: 'uPic (macOS)' },
              { id: 'curl', label: 'cURL / CI' },
            ].map((item) => (
              <Tabs.Trigger
                key={item.id}
                value={item.id}
                className="seg-item shrink-0 data-[state=active]:bg-white dark:data-[state=active]:bg-white/[0.1] data-[state=active]:text-neutral-900 dark:data-[state=active]:text-white data-[state=active]:shadow-[0_1px_3px_rgba(0,0,0,0.08)]"
              >
                {item.label}
              </Tabs.Trigger>
            ))}
          </Tabs.List>
          </div>

          {[
            { id: 'picgo', content: picgoConfig },
            { id: 'lsky', content: lskyConfig },
            { id: 'sharex', content: sharexConfig },
            { id: 'upic', content: upicSnippet },
            { id: 'curl', content: curlSnippet },
          ].map((panel) => (
            <Tabs.Content key={panel.id} value={panel.id} className="relative">
              <div className="absolute top-2 right-2">
                <button
                  onClick={async () => {
                    const ok = await copyToClipboard(panel.content);
                    toast(ok ? t('tokens.configCopied') : t('common.copyFailed'), ok ? 'success' : 'error');
                  }}
                  className="btn-secondary btn-sm"
                >
                  <Copy className="w-3.5 h-3.5" /> {t('tokens.copyConfig')}
                </button>
              </div>
              <pre className="well p-4 pt-14 sm:pt-4 sm:pr-32 text-2xs leading-relaxed font-mono overflow-x-auto text-neutral-700 dark:text-neutral-300">{panel.content}</pre>
            </Tabs.Content>
          ))}
        </Tabs.Root>
      </div>

      {/* Random Image API Builder */}
      <div className="card card-pad space-y-3 text-xs">
        <div className="section-title">
          <Shuffle className="w-4 h-4 text-brand-500" /> {t('tokens.randomTitle')}
        </div>
        <p className="section-desc">{rich('tokens.randomDesc', { param: <code className="font-mono px-1 py-px rounded bg-black/[0.05] dark:bg-white/[0.08] text-brand-700 dark:text-brand-200 break-all">&amp;format=json</code> })}</p>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
          <input
            value={randomAlbum}
            onChange={(e) => setRandomAlbum(e.target.value)}
            placeholder={t('tokens.randomAlbumPlaceholder')}
            className="input font-mono"
          />
          <input
            value={randomTag}
            onChange={(e) => setRandomTag(e.target.value)}
            placeholder={t('tokens.randomTagPlaceholder')}
            className="input"
          />
        </div>
        <div className="flex items-center justify-between gap-2 py-1.5 pl-3.5 pr-1.5 well font-mono text-2xs">
          <span className="truncate min-w-0 text-neutral-700 dark:text-neutral-300">{randomUrl}</span>
          <div className="flex items-center gap-1 shrink-0 font-sans">
            <button
              onClick={async () => {
                const ok = await copyToClipboard(randomUrl);
                toast(ok ? t('tokens.randomCopied') : t('common.copyFailed'), ok ? 'success' : 'error');
              }}
              className="btn-ghost btn-sm px-2.5"
            >
              <Copy className="w-3.5 h-3.5" /> {t('common.copy')}
            </button>
            <a href={randomUrl} target="_blank" rel="noreferrer" aria-label={t('tokens.openInNewWindow')} className="btn-icon">
              <ExternalLink className="w-3.5 h-3.5" />
            </a>
          </div>
        </div>
      </div>
      {/* WebDAV & Chrome Extension Cards */}
      <div className="grid grid-cols-1 md:grid-cols-2 gap-4 sm:gap-5 text-xs">
        <div className="card card-pad space-y-3 flex flex-col">
          <div className="section-title">{t('tokens.webdavTitle')}</div>
          <p className="section-desc">
            {t('tokens.webdavDesc')}
          </p>
          <div className="p-3 well font-mono text-2xs leading-relaxed space-y-1 text-neutral-700 dark:text-neutral-300">
            <div className="truncate">{t('tokens.webdavAddress', { url: `${origin}/webdav/` })}</div>
            <div>{t('tokens.webdavUser')}</div>
            <div>{t('tokens.webdavPassword')}</div>
          </div>
          <button
            onClick={async () => {
              const ok = await copyToClipboard(`${origin}/webdav/`);
              toast(ok ? t('tokens.webdavCopied') : t('common.copyFailed'), ok ? 'success' : 'error');
            }}
            className="btn-secondary btn-sm self-start mt-auto"
          >
            <Copy className="w-3.5 h-3.5" /> {t('tokens.copyWebdav')}
          </button>
        </div>

        <div className="card card-pad space-y-3">
          <div className="section-title">{t('tokens.extensionTitle')}</div>
          <p className="section-desc">
            {rich('tokens.extensionDesc', { path: <code className="font-mono px-1 py-px rounded bg-black/[0.05] dark:bg-white/[0.08] text-brand-700 dark:text-brand-200 break-all">extensions/chrome-extension</code> })}
          </p>
          <ol className="list-decimal pl-4 space-y-1.5 leading-relaxed text-neutral-600 dark:text-neutral-400 marker:text-brand-500">
            <li>{rich('tokens.extensionStep1', { url: <code className="font-mono px-1 py-px rounded bg-black/[0.05] dark:bg-white/[0.08] text-brand-700 dark:text-brand-200 break-all">chrome://extensions</code> })}</li>
            <li>{rich('tokens.extensionStep2', { path: <code className="font-mono px-1 py-px rounded bg-black/[0.05] dark:bg-white/[0.08] text-brand-700 dark:text-brand-200 break-all">extensions/chrome-extension</code> })}</li>
            <li>{t('tokens.extensionStep3')}</li>
          </ol>
        </div>
      </div>
    </div>
  );
}

export default function ApiTokensPage() {
  return (
    <Protected>
      <TokensContent />
    </Protected>
  );
}
