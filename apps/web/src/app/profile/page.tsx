'use client';

import React, { useEffect, useState } from 'react';
import { ShieldCheck, Key, Laptop, Trash2, Save, Languages, Send } from 'lucide-react';
import Link from 'next/link';
import { api, formatBytes } from '@/lib/api';
import { generateQRCodeDataURL } from '@/lib/qrcode';
import { loadCustomTemplates, saveCustomTemplates, type CustomLinkTemplate } from '@/lib/templates';
import { Protected } from '@/components/AppShell';
import { useAuth } from '@/context/AuthContext';
import { useToast } from '@/context/ToastContext';
import { LanguageSegmented } from '@/components/LanguageSwitcher';
import { useI18n } from '@/i18n';

function ProfileContent() {
  const { user, refresh } = useAuth();
  const { toast } = useToast();
  const { t, rich } = useI18n();

  const [bio, setBio] = useState(user?.bio || '');
  const [avatarUrl, setAvatarUrl] = useState(user?.avatar_url || '');
  const [publicProfile, setPublicProfile] = useState(user?.public_profile ?? true);
  const [defaultEngine, setDefaultEngine] = useState<'smart' | 'local' | 'r2'>(user?.default_engine || 'smart');
  const [curPwd, setCurPwd] = useState('');
  const [newPwd, setNewPwd] = useState('');
  const [totpSetup, setTotpSetup] = useState<{ secret: string; otpauth_url: string } | null>(null);
  const [totpCode, setTotpCode] = useState('');
  const [sessions, setSessions] = useState<Array<{ id: string; user_agent: string; ip_address: string; current: boolean; created_at: string }>>([]);
  const [templates, setTemplates] = useState<CustomLinkTemplate[]>([]);
  const [tplName, setTplName] = useState('');
  const [tplBody, setTplBody] = useState('![{name}]({url})');
  const [tgBinding, setTgBinding] = useState<{ bound: boolean; chat_id?: number; telegram_username?: string; created_at?: string } | null>(null);
  const [bindCode, setBindCode] = useState<{ code: string; expires_at: string } | null>(null);
  const [codeCopied, setCodeCopied] = useState(false);

  useEffect(() => {
    if (user) {
      setBio(user.bio);
      setAvatarUrl(user.avatar_url || '');
      setDefaultEngine(user.default_engine);
      setPublicProfile(user.public_profile);
    }
    api.listSessions().then((r) => setSessions(r.sessions || [])).catch(() => {});
    api.getTelegramBinding().then(setTgBinding).catch(() => {});
    setTemplates(loadCustomTemplates());
  }, [user]);

  const saveProfile = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await api.updateProfile({ bio, avatar_url: avatarUrl.trim(), default_engine: defaultEngine, public_profile: publicProfile });
      await refresh();
      toast(t('profile.profileUpdated'));
    } catch (err: unknown) {
      toast(err instanceof Error ? err.message : t('common.saveFailed'), 'error');
    }
  };

  const changePwd = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await api.changePassword(curPwd, newPwd);
      setCurPwd('');
      setNewPwd('');
      toast(t('profile.passwordChanged'));
      api.listSessions().then((r) => setSessions(r.sessions || [])).catch(() => {});
    } catch (err: unknown) {
      toast(err instanceof Error ? err.message : t('profile.passwordChangeFailed'), 'error');
    }
  };

  const pct = user && user.storage_quota_bytes > 0 ? Math.min(100, (user.storage_used_bytes / user.storage_quota_bytes) * 100) : 0;

  return (
    <div className="page max-w-4xl space-y-5 sm:space-y-6">
      <div className="page-header">
        <div>
          <h1 className="page-title">{t('nav.profile')}</h1>
          <p className="page-subtitle">{t('profile.subtitle')}</p>
        </div>
      </div>

      {/* Quota Card */}
      {user && (
        <div className="card card-pad relative overflow-hidden">
          <div aria-hidden className="pointer-events-none absolute -top-24 -right-16 w-64 h-64 rounded-full bg-brand-gradient opacity-[0.08] dark:opacity-[0.14] blur-3xl" />
          <div className="relative flex items-center gap-4">
            {avatarUrl ? (
              <img src={avatarUrl} alt={t('profile.avatarAlt')} className="w-12 h-12 sm:w-14 sm:h-14 rounded-full object-cover ring-2 ring-brand-500/30 shrink-0" />
            ) : (
              <div className="w-12 h-12 sm:w-14 sm:h-14 rounded-full bg-brand-gradient text-white flex items-center justify-center text-lg font-semibold uppercase shrink-0 shadow-glow">
                {user.username[0]}
              </div>
            )}
            <div className="min-w-0 flex-1 space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs">
                <span className="flex items-center gap-2 min-w-0">
                  <span className="font-semibold text-sm truncate">{user.username}</span>
                  <span className="badge badge-brand uppercase">{user.role}</span>
                </span>
                <span className="tabular-nums font-mono text-2xs text-neutral-500">
                  {formatBytes(user.storage_used_bytes)} / {formatBytes(user.storage_quota_bytes)}
                </span>
              </div>
              <div className="progress-track h-2">
                <div className="progress-bar" style={{ width: `${pct}%` }} />
              </div>
            </div>
          </div>
        </div>
      )}

      <div className="grid grid-cols-1 md:grid-cols-2 gap-5 sm:gap-6">
        <form onSubmit={saveProfile} className="card card-pad space-y-3 text-xs">
          <div className="section-title">{t('profile.basics')}</div>
          <div className="flex items-center gap-3">
            {avatarUrl ? (
              <img src={avatarUrl} alt={t('profile.avatarAlt')} className="w-10 h-10 rounded-full object-cover ring-1 ring-black/10 dark:ring-white/15 shrink-0" />
            ) : (
              <div className="w-10 h-10 rounded-full bg-brand-500/10 text-brand-700 dark:text-brand-200 flex items-center justify-center font-semibold uppercase shrink-0">
                {user?.username?.[0] || 'U'}
              </div>
            )}
            <input
              value={avatarUrl}
              onChange={(e) => setAvatarUrl(e.target.value)}
              placeholder={t('profile.avatarPlaceholder')}
              className="input flex-1 min-w-0"
            />
          </div>
          <textarea
            value={bio}
            onChange={(e) => setBio(e.target.value)}
            placeholder={t('profile.bioPlaceholder')}
            rows={3}
            className="input"
          />
          <select
            value={defaultEngine}
            onChange={(e) => setDefaultEngine(e.target.value as 'smart' | 'local' | 'r2')}
            className="select"
          >
            <option value="smart">{t('profile.engineSmart')}</option>
            <option value="local">Local NVMe</option>
            <option value="r2">Cloudflare R2</option>
          </select>
          <label className="flex items-center gap-2.5 min-h-[2.5rem] px-3.5 well text-neutral-600 dark:text-neutral-300 cursor-pointer">
            <input type="checkbox" checked={publicProfile} onChange={(e) => setPublicProfile(e.target.checked)} />
            <span>{t('profile.publicProfileToggle', { path: `/u/${user?.username ?? ''}` })}</span>
          </label>
          <div className="flex flex-wrap items-center gap-2 pt-1">
            <button type="submit" className="btn-primary">
              <Save className="w-3.5 h-3.5" /> {t('profile.saveSettings')}
            </button>
            {user && (
              <Link href={`/u/${encodeURIComponent(user.username)}`} className="btn-ghost">
                {t('profile.viewPublicProfile')}
              </Link>
            )}
          </div>
        </form>

        <form onSubmit={changePwd} className="card card-pad space-y-3 text-xs">
          <div className="section-title"><Key className="w-4 h-4 text-brand-500" /> {t('profile.changePassword')}</div>
          <p className="section-desc">{t('profile.changePasswordDesc')}</p>
          <input
            type="password"
            required
            value={curPwd}
            onChange={(e) => setCurPwd(e.target.value)}
            placeholder={t('profile.currentPassword')}
            className="input"
          />
          <input
            type="password"
            required
            value={newPwd}
            onChange={(e) => setNewPwd(e.target.value)}
            placeholder={t('profile.newPassword')}
            className="input"
          />
          <button type="submit" className="btn-primary">
            {t('profile.updatePassword')}
          </button>
        </form>
      </div>

      {/* 2FA */}
      <div className="card card-pad space-y-3 text-xs">
        <div className="section-header">
          <div className="section-title">
            <ShieldCheck className="w-4 h-4 text-brand-500" /> {t('profile.twoFactorTitle')}
          </div>
          <span className={`badge ${user?.totp_enabled ? 'badge-success' : ''}`}>
            {user?.totp_enabled ? t('profile.twoFactorOn') : t('profile.twoFactorOff')}
          </span>
        </div>

        <p className="section-desc">{t('profile.twoFactorDesc')}</p>
        {!user?.totp_enabled ? (
          totpSetup ? (
            <div className="space-y-2.5 pt-2">
              <div className="flex flex-col sm:flex-row items-center gap-4 p-3 sm:p-4 well">
                <img src={generateQRCodeDataURL(totpSetup.otpauth_url, 144)} alt={t('profile.twoFactorQrAlt')} className="w-32 h-32 rounded-xl bg-white p-1.5 shrink-0" />
                <div className="space-y-1 min-w-0 text-center sm:text-left">
                  <div className="font-medium">{t('profile.twoFactorScan')}</div>
                  <div className="font-mono text-2xs text-neutral-400 break-all">{t('profile.twoFactorManualKey', { secret: totpSetup.secret })}</div>
                </div>
              </div>
              <div className="flex flex-col min-[420px]:flex-row gap-2">
                <input
                  value={totpCode}
                  onChange={(e) => setTotpCode(e.target.value)}
                  placeholder={t('profile.twoFactorCodePlaceholder')}
                  className="input flex-1 min-w-0 font-mono tracking-wider"
                />
                <button
                  onClick={async () => {
                    try {
                      await api.verify2FA(totpCode, true);
                      await refresh();
                      setTotpSetup(null);
                      toast(t('profile.twoFactorEnabled'));
                    } catch (err: unknown) {
                      toast(err instanceof Error ? err.message : t('profile.verifyFailed'), 'error');
                    }
                  }}
                  className="btn-primary"
                >
                  {t('profile.verifyAndEnable')}
                </button>
              </div>
            </div>
          ) : (
            <button
              onClick={async () => {
                try {
                  setTotpSetup(await api.setup2FA());
                } catch (err: unknown) {
                  toast(err instanceof Error ? err.message : t('profile.twoFactorSetupFailed'), 'error');
                }
              }}
              className="btn-secondary"
            >
              {t('profile.twoFactorSetup')}
            </button>
          )
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <input
              value={totpCode}
              onChange={(e) => setTotpCode(e.target.value)}
              placeholder={t('profile.twoFactorDisablePlaceholder')}
              className="input flex-1 min-w-[180px] font-mono tracking-wider"
            />
            <button
              onClick={async () => {
                if (!totpCode.trim()) {
                  toast(t('profile.twoFactorCodeRequired'), 'error');
                  return;
                }
                try {
                  await api.verify2FA(totpCode.trim(), false);
                  setTotpCode('');
                  await refresh();
                  toast(t('profile.twoFactorDisabled'));
                } catch (err: unknown) {
                  toast(err instanceof Error ? err.message : t('profile.twoFactorDisableFailed'), 'error');
                }
              }}
              className="btn-danger"
            >
              {t('profile.twoFactorDisable')}
            </button>
          </div>
        )}
      </div>

      {/* Language */}
      <div className="card card-pad text-xs flex flex-col min-[420px]:flex-row min-[420px]:items-center justify-between gap-3">
        <div className="min-w-0">
          <div className="section-title"><Languages className="w-4 h-4 text-brand-500" /> {t('language.label')}</div>
          <p className="section-desc mt-1">{t('profile.languageDesc')}</p>
        </div>
        <LanguageSegmented className="self-start min-[420px]:self-auto shrink-0" />
      </div>

      {/* Custom Link Copy Templates */}
      <div className="card card-pad space-y-3 text-xs">
        <div>
          <div className="section-title">{t('profile.templatesTitle')}</div>
          <p className="section-desc mt-1">
            {rich('profile.templatesDesc', {
              url: <code className="font-mono px-1 py-px rounded bg-black/[0.05] dark:bg-white/[0.08] text-brand-700 dark:text-brand-200">{'{url}'}</code>,
              thumb: <code className="font-mono px-1 py-px rounded bg-black/[0.05] dark:bg-white/[0.08] text-brand-700 dark:text-brand-200">{'{thumb}'}</code>,
              share: <code className="font-mono px-1 py-px rounded bg-black/[0.05] dark:bg-white/[0.08] text-brand-700 dark:text-brand-200">{'{share}'}</code>,
              name: <code className="font-mono px-1 py-px rounded bg-black/[0.05] dark:bg-white/[0.08] text-brand-700 dark:text-brand-200">{'{name}'}</code>,
              code: <code className="font-mono px-1 py-px rounded bg-black/[0.05] dark:bg-white/[0.08] text-brand-700 dark:text-brand-200">{'{code}'}</code>,
            })}
          </p>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
          <input
            value={tplName}
            onChange={(e) => setTplName(e.target.value)}
            placeholder={t('profile.templateNamePlaceholder')}
            className="input"
          />
          <input
            value={tplBody}
            onChange={(e) => setTplBody(e.target.value)}
            placeholder="![{name}]({url})"
            className="input sm:col-span-2 font-mono"
          />
        </div>
        <button
          type="button"
          onClick={() => {
            if (!tplName.trim() || !tplBody.trim()) {
              toast(t('profile.templateRequired'), 'error');
              return;
            }
            const next = [...templates, { id: String(Date.now()), name: tplName.trim(), template: tplBody.trim() }];
            setTemplates(next);
            saveCustomTemplates(next);
            setTplName('');
            toast(t('profile.templateAdded'));
          }}
          className="btn-secondary"
        >
          {t('profile.addTemplate')}
        </button>
        <div className="space-y-1.5 pt-1">
          {templates.map((tpl) => (
            <div key={tpl.id} className="flex items-center justify-between gap-2 py-2 pl-3.5 pr-1.5 well">
              <div className="min-w-0">
                <div className="font-medium">{tpl.name}</div>
                <div className="font-mono text-2xs text-neutral-400 truncate">{tpl.template}</div>
              </div>
              <button
                type="button"
                onClick={() => {
                  const next = templates.filter((x) => x.id !== tpl.id);
                  setTemplates(next);
                  saveCustomTemplates(next);
                  toast(t('profile.templateDeleted'));
                }}
                aria-label={t('profile.deleteTemplate')}
                className="btn-icon hover:text-rose-500 hover:bg-rose-500/10 dark:hover:text-rose-400 dark:hover:bg-rose-500/10"
              >
                <Trash2 className="w-3.5 h-3.5" />
              </button>
            </div>
          ))}
        </div>
      </div>

      {/* Active Sessions */}
      <div className="card card-pad space-y-3 text-xs">
        <div className="section-title"><Laptop className="w-4 h-4 text-brand-500" /> {t('profile.sessionsTitle')}</div>
        <div className="space-y-2">
          {sessions.map((s) => (
            <div key={s.id} className={`flex items-center justify-between gap-2 py-2.5 pl-3.5 pr-1.5 well ${s.current ? 'ring-1 ring-inset ring-brand-500/25' : ''}`}>
              <div className="min-w-0">
                <div className="font-medium truncate max-w-md">{s.user_agent || t('profile.unknownClient')}</div>
                <div className="text-2xs text-neutral-400 font-mono">
                  IP: {s.ip_address} {s.current && <span className="badge badge-brand ml-1 font-sans">{t('profile.currentDevice')}</span>}
                </div>
              </div>
              {!s.current && (
                <button
                  onClick={async () => {
                    try {
                      await api.revokeSession(s.id);
                      setSessions((prev) => prev.filter((x) => x.id !== s.id));
                      toast(t('profile.sessionRevoked'));
                    } catch (err: unknown) {
                      toast(err instanceof Error ? err.message : t('profile.sessionRevokeFailed'), 'error');
                    }
                  }}
                  aria-label={t('profile.revokeSession')}
                  className="btn-icon hover:text-rose-500 hover:bg-rose-500/10 dark:hover:text-rose-400 dark:hover:bg-rose-500/10"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              )}
            </div>
          ))}
        </div>
      </div>

      {/* Telegram Binding */}
      <div className="card card-pad space-y-3 text-xs">
        <div className="section-title"><Send className="w-4 h-4 text-brand-500" /> {t('tgbind.title')}</div>
        <p className="text-neutral-500 dark:text-neutral-400">{t('tgbind.desc')}</p>
        {tgBinding?.bound ? (
          <div className="space-y-2">
            <div className="well py-2.5 pl-3.5 pr-1.5">{t('tgbind.boundAs', { username: tgBinding.telegram_username || '', chatId: String(tgBinding.chat_id ?? '') })}</div>
            <button
              type="button"
              className="btn-danger"
              onClick={async () => {
                try {
                  await api.unbindTelegram();
                  setTgBinding({ bound: false });
                  setBindCode(null);
                  toast(t('tgbind.unbound'));
                } catch (err: unknown) {
                  toast(err instanceof Error ? err.message : t('tgbind.unbindFailed'), 'error');
                }
              }}
            >
              {t('tgbind.unbind')}
            </button>
          </div>
        ) : (
          <div className="space-y-2">
            <div className="text-neutral-500 dark:text-neutral-400">{t('tgbind.notBound')}</div>
            {bindCode && (
              <div className="space-y-1">
                <div className="flex items-center gap-2">
                  <code className="font-mono text-lg tracking-[0.3em]">{bindCode.code}</code>
                  <button
                    type="button"
                    className="btn-secondary"
                    onClick={() => {
                      navigator.clipboard?.writeText(bindCode.code).then(() => setCodeCopied(true)).catch(() => {});
                    }}
                  >
                    {codeCopied ? t('tgbind.copied') : t('tgbind.copy')}
                  </button>
                </div>
                <div className="text-2xs text-neutral-400">{t('tgbind.codeHint')}</div>
                <div className="text-2xs text-neutral-400">{t('tgbind.codeExpires', { time: new Date(bindCode.expires_at).toLocaleString() })}</div>
              </div>
            )}
            <button
              type="button"
              className="btn-primary"
              onClick={async () => {
                try {
                  const r = await api.createTelegramBindCode();
                  setBindCode({ code: r.code, expires_at: r.expires_at });
                  setCodeCopied(false);
                } catch (err: unknown) {
                  toast(err instanceof Error ? err.message : t('tgbind.generateFailed'), 'error');
                }
              }}
            >
              {bindCode ? t('tgbind.generateAgain') : t('tgbind.generate')}
            </button>
          </div>
        )}
      </div>
    </div>
  );
}

export default function ProfilePage() {
  return (
    <Protected>
      <ProfileContent />
    </Protected>
  );
}
