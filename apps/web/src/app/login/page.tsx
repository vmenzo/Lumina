'use client';

import React, { Suspense, useEffect, useState } from 'react';
import Link from 'next/link';
import { useRouter, useSearchParams } from 'next/navigation';
import { motion } from 'motion/react';
import * as Tabs from '@radix-ui/react-tabs';
import { KeyRound, ShieldCheck, Compass, Sun, Moon } from 'lucide-react';
import { api, setToken } from '@/lib/api';
import { useAuth } from '@/context/AuthContext';
import { useTheme } from '@/context/ThemeContext';
import { useToast } from '@/context/ToastContext';
import { LogoMark } from '@/components/Logo';
import { LanguageMenuButton } from '@/components/LanguageSwitcher';
import { useT } from '@/i18n';

function LoginForm() {
  const [mode, setMode] = useState<'login' | 'register'>('login');
  const [identifier, setIdentifier] = useState('');
  const [username, setUsername] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [inviteCode, setInviteCode] = useState('');
  const [totpCode, setTotpCode] = useState('');
  const [need2FA, setNeed2FA] = useState(false);
  const [forgotMode, setForgotMode] = useState(false);
  const [verifyMode, setVerifyMode] = useState(false);
  const [verifyEmail, setVerifyEmail] = useState('');
  const [verifyCode, setVerifyCode] = useState('');
  const [resetEmail, setResetEmail] = useState('');
  const [resetCode, setResetCode] = useState('');
  const [resetNewPwd, setResetNewPwd] = useState('');
  const [resendSeconds, setResendSeconds] = useState(0);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (resendSeconds <= 0) return;
    const timer = setTimeout(() => setResendSeconds((seconds) => Math.max(0, seconds - 1)), 1000);
    return () => clearTimeout(timer);
  }, [resendSeconds]);

  const t = useT();
  const { setSession } = useAuth();
  const { dark, toggle } = useTheme();
  const { toast } = useToast();
  const router = useRouter();
  const sp = useSearchParams();

  useEffect(() => {
    const oauthOk = sp.get('oauth_ok');
    const oauthErr = sp.get('error');
    if (oauthOk === '1') {
      api.refreshSession()
        .then(async (res) => {
          if (res.token && res.user) {
            await setSession(res.token, res.user);
            toast(t('auth.oauthSuccess'));
            router.replace('/gallery');
          } else {
            toast(t('auth.loginFailed'), 'error');
          }
        })
        .catch(() => toast(t('auth.oauthRestoreFailed'), 'error'));
    } else if (oauthErr) {
      if (oauthErr === 'two_factor_password_required') {
        setNeed2FA(true);
        toast(t('auth.twoFactorPasswordRequired'), 'info');
      } else {
        toast(t('auth.oauthFailed', { error: oauthErr }), 'error');
      }
    }
  }, [sp, setSession, router, toast]);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    try {
      if (mode === 'login') {
        let res;
        try {
          res = await api.login(identifier, password, totpCode);
        } catch (loginErr: unknown) {
          // Unverified accounts fail login with a machine-readable code;
          // route them into the verification flow instead of a dead end.
          const data = (loginErr as { data?: { code?: string; email?: string } })?.data;
          if (data?.code === 'email_not_verified') {
            setVerifyEmail(data.email || identifier);
            setVerifyCode('');
            setVerifyMode(true);
            toast(t('auth.emailNotVerified'), 'info');
            return;
          }
          throw loginErr;
        }
        if (res.require_2fa) {
          setNeed2FA(true);
          toast(res.message || t('auth.enter2FA'), 'info');
          return;
        }
        if (res.token && res.user) {
          await setSession(res.token, res.user);
          toast(t('auth.welcomeBack', { name: res.user.username }));
          router.push('/gallery');
        } else {
          toast(t('auth.loginFailed'), 'error');
        }
      } else {
        const res = await api.register(username, email, password, inviteCode);
        if (res.email_verification_required) {
          // New accounts start unverified: no session is issued until the
          // emailed code is confirmed.
          setVerifyEmail(res.email || email);
          setVerifyCode('');
          setVerifyMode(true);
          if (res.mail_sent === false) {
            toast(t('auth.verifyMailNotSent'), 'error');
          } else {
            toast(res.message || t('auth.verifyMailSent'));
          }
          return;
        }
        if (res.token && res.user) {
          await setSession(res.token, res.user);
          toast(t('auth.registered'));
          router.push('/gallery');
        } else {
          toast(t('auth.registerFailed'), 'error');
        }
      }
    } catch (err: unknown) {
      toast(err instanceof Error ? err.message : t('common.operationFailed'), 'error');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="relative isolate min-h-[100dvh] flex flex-col justify-between overflow-hidden px-4 py-5 sm:px-8 sm:py-6">
      {/* Decorative brand background (static; no motion) */}
      <div aria-hidden className="pointer-events-none fixed inset-0 -z-10 overflow-hidden">
        <div
          className="absolute inset-0"
          style={{
            background:
              'radial-gradient(ellipse 70% 50% at 50% -8%, rgba(99,102,241,0.22) 0%, transparent 60%), radial-gradient(ellipse 45% 40% at 92% 12%, rgba(217,70,239,0.12) 0%, transparent 60%), radial-gradient(ellipse 40% 35% at 6% 88%, rgba(139,92,246,0.12) 0%, transparent 60%)',
          }}
        />
        <div
          className="absolute inset-0 opacity-[0.35] dark:opacity-[0.25] [mask-image:radial-gradient(ellipse_70%_60%_at_50%_30%,black,transparent)]"
          style={{
            backgroundImage:
              'linear-gradient(to right, rgba(128,128,140,0.12) 1px, transparent 1px), linear-gradient(to bottom, rgba(128,128,140,0.12) 1px, transparent 1px)',
            backgroundSize: '44px 44px',
          }}
        />
      </div>

      {/* Minimal Top Utility Bar (Only Brand + Explore + Theme Toggle) */}
      <div className="max-w-5xl w-full mx-auto flex items-center justify-between gap-3">
        <Link href="/explore" className="flex items-center gap-2.5 group rounded-xl" aria-label={t('nav.homeAria')}>
          <LogoMark size={32} className="group-hover:scale-105 transition-transform drop-shadow-[0_4px_12px_rgba(124,92,246,0.35)]" />
          <span className="font-semibold tracking-tight text-[15px] text-neutral-900 dark:text-white">Lumina</span>
        </Link>

        <div className="flex items-center gap-1.5">
          <Link href="/explore" className="btn-ghost btn-sm">
            <Compass className="w-3.5 h-3.5" /> {t('nav.explore')}
          </Link>
          <LanguageMenuButton />
          <button type="button" onClick={toggle} className="btn-icon" title={t('shell.toggleTheme')} aria-label={t('shell.toggleTheme')}>
            {dark ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
          </button>
        </div>
      </div>

      {/* Centered Auth Card */}
      <div className="flex-1 flex items-center justify-center py-8 sm:py-12">
        <motion.div
          initial={{ opacity: 0, y: 12 }}
          animate={{ opacity: 1, y: 0 }}
          transition={{ duration: 0.22 }}
          className="relative w-full max-w-[420px]"
        >
          {/* Soft brand halo behind the card */}
          <div aria-hidden className="absolute -inset-px rounded-[1.6rem] bg-brand-gradient opacity-25 dark:opacity-30 blur-xl" />
          <div className="relative p-6 sm:p-8 rounded-sheet bg-white/95 dark:bg-[#131318]/95 backdrop-blur-xl border border-black/[0.07] dark:border-white/[0.08] shadow-float dark:shadow-float-dark">
            <div className="mb-6 text-center">
              <LogoMark size={52} className="mx-auto mb-4 drop-shadow-[0_8px_20px_rgba(124,92,246,0.45)]" />
              <h1 className="text-xl font-semibold tracking-tight text-neutral-900 dark:text-white">
                {t('auth.titleBefore')}<span className="text-gradient">Lumina</span>{t('auth.titleAfter')}
              </h1>
            </div>

            {verifyMode ? (
              <div className="space-y-3 text-xs">
                <div className="font-medium text-sm text-center pb-1 text-neutral-900 dark:text-white">{t('auth.verifyTitle')}</div>
                <p className="hint mt-0 px-0.5">{t('auth.verifyHint', { email: verifyEmail })}</p>
                <input
                  aria-label={t('auth.emailCodeAria')}
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  maxLength={6}
                  value={verifyCode}
                  onChange={(e) => setVerifyCode(e.target.value)}
                  placeholder={t('auth.emailCodePlaceholder')}
                  className="input font-mono tracking-widest"
                />
                <button
                  type="button"
                  disabled={busy || verifyCode.length !== 6}
                  onClick={async () => {
                    setBusy(true);
                    try {
                      const r = await api.verifyEmail(verifyEmail, verifyCode);
                      if (r.token && r.user) {
                        await setSession(r.token, r.user);
                        toast(t('auth.verifySuccess'));
                        router.push('/gallery');
                      } else if (r.email_verified) {
                        toast(t('auth.verifySuccess'));
                        setVerifyMode(false);
                      } else {
                        toast(t('auth.verifyFailed'), 'error');
                      }
                    } catch (e: unknown) {
                      toast(e instanceof Error ? e.message : t('auth.verifyFailed'), 'error');
                    } finally {
                      setBusy(false);
                    }
                  }}
                  className="btn-primary w-full"
                >
                  {t('auth.verifySubmit')}
                </button>
                <button
                  type="button"
                  disabled={busy || !verifyEmail || resendSeconds > 0}
                  onClick={async () => {
                    setBusy(true);
                    try {
                      const r = await api.sendEmailVerification(verifyEmail);
                      setResendSeconds(r.resend_after_seconds ?? 60);
                      toast(r.message || t('auth.codeSent'));
                    } catch (e: unknown) {
                      toast(e instanceof Error ? e.message : t('auth.sendFailed'), 'error');
                    } finally {
                      setBusy(false);
                    }
                  }}
                  className="btn-secondary w-full"
                >
                  {resendSeconds > 0 ? t('auth.resendIn', { count: resendSeconds }) : t('auth.verifyResend')}
                </button>
                <button type="button" onClick={() => setVerifyMode(false)} className="btn-ghost w-full">
                  {t('auth.backToLogin')}
                </button>
              </div>
            ) : forgotMode ? (
              <div className="space-y-3 text-xs">
                <div className="font-medium text-sm text-center pb-1 text-neutral-900 dark:text-white">{t('auth.forgotTitle')}</div>
                <input
                  type="email"
                  aria-label={t('auth.resetEmailAria')}
                  value={resetEmail}
                  onChange={(e) => setResetEmail(e.target.value)}
                  placeholder={t('auth.resetEmailPlaceholder')}
                  className="input"
                />
                <button
                  type="button"
                  disabled={busy || !resetEmail || resendSeconds > 0}
                  onClick={async () => {
                    setBusy(true);
                    try {
                      const r = await api.forgotPassword(resetEmail);
                      setResendSeconds(r.resend_after_seconds ?? 60);
                      toast(r.message || t('auth.codeSent'));
                    } catch (e: unknown) {
                      toast(e instanceof Error ? e.message : t('auth.sendFailed'), 'error');
                    } finally {
                      setBusy(false);
                    }
                  }}
                  className="btn-secondary w-full"
                >
                  {resendSeconds > 0 ? t('auth.resendIn', { count: resendSeconds }) : t('auth.sendCode')}
                </button>
                <p className="hint mt-0 px-0.5">{t('auth.resetHint')}</p>
                <input
                  aria-label={t('auth.emailCodeAria')}
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  maxLength={6}
                  value={resetCode}
                  onChange={(e) => setResetCode(e.target.value)}
                  placeholder={t('auth.emailCodePlaceholder')}
                  className="input font-mono tracking-widest"
                />
                <input
                  type="password"
                  aria-label={t('auth.newPasswordAria')}
                  autoComplete="new-password"
                  value={resetNewPwd}
                  onChange={(e) => setResetNewPwd(e.target.value)}
                  placeholder={t('auth.newPasswordPlaceholder')}
                  className="input"
                />
                <button
                  type="button"
                  disabled={busy}
                  onClick={async () => {
                    setBusy(true);
                    try {
                      const r = await api.resetPassword(resetEmail, resetCode, resetNewPwd);
                      setToken(null);
                      setResetCode('');
                      setResetNewPwd('');
                      setPassword('');
                      setNeed2FA(false);
                      toast(r.message || t('auth.passwordReset'));
                      setForgotMode(false);
                    } catch (e: unknown) {
                      toast(e instanceof Error ? e.message : t('auth.resetFailed'), 'error');
                    } finally {
                      setBusy(false);
                    }
                  }}
                  className="btn-primary w-full"
                >
                  {t('auth.confirmReset')}
                </button>
                <button type="button" onClick={() => setForgotMode(false)} className="btn-ghost w-full">
                  {t('auth.backToLogin')}
                </button>
              </div>
            ) : (
              <Tabs.Root
                value={mode}
                onValueChange={(v) => {
                  setMode(v as 'login' | 'register');
                  setNeed2FA(false);
                }}
              >
                <Tabs.List className="seg grid grid-cols-2 w-full mb-5">
                  <Tabs.Trigger
                    value="login"
                    className="seg-item data-[state=active]:bg-white dark:data-[state=active]:bg-white/[0.1] data-[state=active]:text-neutral-900 dark:data-[state=active]:text-white data-[state=active]:shadow-[0_1px_3px_rgba(0,0,0,0.08)]"
                  >
                    {t('auth.tabLogin')}
                  </Tabs.Trigger>
                  <Tabs.Trigger
                    value="register"
                    className="seg-item data-[state=active]:bg-white dark:data-[state=active]:bg-white/[0.1] data-[state=active]:text-neutral-900 dark:data-[state=active]:text-white data-[state=active]:shadow-[0_1px_3px_rgba(0,0,0,0.08)]"
                  >
                    {t('auth.tabRegister')}
                  </Tabs.Trigger>
                </Tabs.List>

                <form onSubmit={submit} className="space-y-3 text-xs">
                  {mode === 'login' ? (
                    <>
                      <input
                        required
                        value={identifier}
                        onChange={(e) => setIdentifier(e.target.value)}
                        placeholder={t('auth.identifierPlaceholder')}
                        className="input"
                      />
                      <input
                        required
                        type="password"
                        value={password}
                        onChange={(e) => setPassword(e.target.value)}
                        placeholder={t('auth.passwordPlaceholder')}
                        className="input"
                      />
                      {need2FA && (
                        <div className="input-group">
                          <ShieldCheck className="input-icon text-brand-500" />
                          <input
                            required
                            autoFocus
                            value={totpCode}
                            onChange={(e) => setTotpCode(e.target.value)}
                            placeholder={t('auth.totpPlaceholder')}
                            className="input font-mono tracking-widest"
                          />
                        </div>
                      )}
                    </>
                  ) : (
                    <>
                      <input
                        required
                        value={username}
                        onChange={(e) => setUsername(e.target.value)}
                        placeholder={t('auth.usernamePlaceholder')}
                        className="input"
                      />
                      <input
                        required
                        type="email"
                        value={email}
                        onChange={(e) => setEmail(e.target.value)}
                        placeholder={t('auth.emailPlaceholder')}
                        className="input"
                      />
                      <input
                        required
                        type="password"
                        value={password}
                        onChange={(e) => setPassword(e.target.value)}
                        placeholder={t('auth.passwordMinPlaceholder')}
                        className="input"
                      />
                      <div className="input-group">
                        <KeyRound className="input-icon" />
                        <input
                          value={inviteCode}
                          onChange={(e) => setInviteCode(e.target.value)}
                          placeholder={t('auth.invitePlaceholder')}
                          className="input"
                        />
                      </div>
                    </>
                  )}

                  <button disabled={busy} type="submit" className="btn-primary btn-lg w-full !mt-5 font-semibold">
                    {busy ? t('auth.processing') : mode === 'login' ? t('auth.submitLogin') : t('auth.submitRegister')}
                  </button>
                </form>

                <div className="mt-6 space-y-3">
                  <div className="flex items-center gap-3 text-2xs text-neutral-400">
                    <span className="h-px flex-1 bg-black/[0.07] dark:bg-white/[0.08]" />
                    {t('auth.oauthDivider')}
                    <span className="h-px flex-1 bg-black/[0.07] dark:bg-white/[0.08]" />
                  </div>
                  <div className="grid grid-cols-2 gap-2.5">
                    <a href="/api/v1/auth/oauth/github" className="btn-secondary">
                      GitHub
                    </a>
                    <a href="/api/v1/auth/oauth/google" className="btn-secondary">
                      Google
                    </a>
                  </div>
                </div>

                <div className="mt-4 text-center">
                  <button
                    type="button"
                    onClick={() => setForgotMode(true)}
                    className="min-h-[2.25rem] px-2 text-2xs text-neutral-400 hover:text-brand-600 dark:hover:text-brand-300 transition-colors"
                  >
                    {t('auth.forgotLink')}
                  </button>
                </div>
              </Tabs.Root>
            )}
          </div>
        </motion.div>
      </div>

      {/* Minimal Bottom Caption */}
      <div className="text-center text-2xs text-neutral-400 dark:text-neutral-500">
        © 2026 Lumina
      </div>
    </div>
  );
}

function LoginFallback() {
  const t = useT();
  return <div className="min-h-[100dvh] flex items-center justify-center loading-text">{t('common.loading')}</div>;
}

export default function LoginPage() {
  return (
    <Suspense fallback={<LoginFallback />}>
      <LoginForm />
    </Suspense>
  );
}
