'use client';

import React from 'react';
import Link from 'next/link';
import { usePathname } from 'next/navigation';
import {
  Image as ImageIcon, Compass, FolderKanban, Stamp, KeyRound,
  Trash2, ShieldCheck, Upload, BarChart3, HardDrive, Globe, LogIn
} from 'lucide-react';
import { useAuth } from '@/context/AuthContext';
import { formatBytes } from '@/lib/api';
import { LogoMark } from '@/components/Logo';
import { useT } from '@/i18n';

interface SidebarProps {
  onOpenUpload: () => void;
}

export const Sidebar: React.FC<SidebarProps> = ({ onOpenUpload }) => {
  const { user } = useAuth();
  const pathname = usePathname();
  const t = useT();

  const workspaceItems = user
    ? [
        { to: '/gallery', label: t('nav.galleryShort'), icon: ImageIcon },
        { to: '/albums', label: t('nav.albumsShort'), icon: FolderKanban },
        { to: '/analytics', label: t('nav.analytics'), icon: BarChart3 },
        { to: '/trash', label: t('nav.trash'), icon: Trash2 },
      ]
    : [];

  const toolItems = user
    ? [
        { to: '/watermarks', label: t('sidebar.watermarks'), icon: Stamp },
        { to: '/tokens', label: 'API', icon: KeyRound },
        { to: '/explore', label: t('nav.exploreShort'), icon: Compass },
        ...(user.role === 'admin' ? [{ to: '/admin', label: t('nav.admin'), icon: ShieldCheck }] : []),
      ]
    : [{ to: '/explore', label: t('nav.exploreShort'), icon: Compass }];

  const quotaPct =
    user && user.storage_quota_bytes > 0
      ? Math.min(100, Math.round((user.storage_used_bytes / user.storage_quota_bytes) * 100))
      : 0;

  const renderItem = (item: { to: string; label: string; icon: React.ComponentType<{ className?: string }> }) => {
    const active = pathname.startsWith(item.to);
    const Icon = item.icon;
    return (
      <Link
        key={item.to}
        href={item.to}
        title={item.label}
        aria-current={active ? 'page' : undefined}
        className={`nav-item justify-center lg:justify-start px-0 lg:px-3 ${active ? 'nav-item-active' : ''}`}
      >
        {active && (
          <span
            aria-hidden
            className="absolute left-0 lg:-left-3 top-1/2 -translate-y-1/2 h-5 w-[3px] rounded-r-full bg-brand-gradient"
          />
        )}
        <Icon className={`w-[18px] h-[18px] lg:w-4 lg:h-4 shrink-0 ${active ? 'text-brand-600 dark:text-brand-300' : ''}`} />
        <span className="hidden lg:inline truncate">{item.label}</span>
      </Link>
    );
  };

  return (
    <aside className="hidden md:flex md:w-[76px] lg:w-60 xl:w-64 shrink-0 flex-col sticky top-0 h-[100dvh] pt-safe border-r border-black/[0.06] dark:border-white/[0.07] bg-white/70 dark:bg-[#0E0E12]/80 backdrop-blur-xl z-30">
      {/* Brand */}
      <div className="h-16 px-3 lg:px-5 flex items-center justify-center lg:justify-start shrink-0">
        <Link href={user ? '/gallery' : '/explore'} className="flex items-center gap-2.5 group rounded-xl" aria-label={t('nav.homeAria')}>
          <LogoMark size={32} className="transition-transform duration-200 group-hover:scale-105 drop-shadow-[0_4px_12px_rgba(124,92,246,0.35)]" />
          <span className="hidden lg:block font-semibold tracking-tight text-[15px] text-neutral-900 dark:text-white">Lumina</span>
        </Link>
      </div>

      {/* Prominent Upload CTA */}
      <div className="px-3.5 lg:px-4 pt-1 pb-3 shrink-0">
        <button onClick={onOpenUpload} title={t('sidebar.upload')} aria-label={t('sidebar.upload')} className="btn-primary w-full px-0 lg:px-4">
          <Upload className="w-4 h-4 shrink-0" />
          <span className="hidden lg:inline">{t('sidebar.upload')}</span>
        </button>
      </div>

      {/* Grouped Navigation */}
      <nav className="flex-1 overflow-y-auto no-scrollbar px-3.5 lg:px-4 py-2 space-y-6">
        {workspaceItems.length > 0 && (
          <div className="space-y-1">
            <div className="hidden lg:block px-3 pb-1.5 eyebrow">{t('sidebar.workspace')}</div>
            {workspaceItems.map(renderItem)}
          </div>
        )}

        <div className="space-y-1">
          <div className="hidden lg:block px-3 pb-1.5 eyebrow">{t('sidebar.tools')}</div>
          {workspaceItems.length > 0 && <div className="lg:hidden mx-auto mb-2 w-6 divider" />}
          {toolItems.map(renderItem)}
        </div>
      </nav>

      {/* Bottom Storage Quota Card (Desktop) or Login CTA */}
      <div className="px-3.5 lg:px-4 pt-3 pb-[max(0.875rem,env(safe-area-inset-bottom))] border-t border-black/[0.05] dark:border-white/[0.06] shrink-0">
        {user ? (
          <div className="space-y-2">
            <div className="hidden lg:block p-3 well space-y-2 text-2xs">
              <div className="flex items-center justify-between text-neutral-500 dark:text-neutral-400">
                <span className="flex items-center gap-1.5 font-medium">
                  <HardDrive className="w-3.5 h-3.5" /> {t('sidebar.storage')}
                </span>
                <span className="font-mono tabular-nums text-neutral-700 dark:text-neutral-200">{quotaPct}%</span>
              </div>
              <div className="progress-track">
                <div className="progress-bar" style={{ width: `${quotaPct}%` }} />
              </div>
              <div className="flex items-center justify-between text-3xs font-mono text-neutral-400 tabular-nums">
                <span>{formatBytes(user.storage_used_bytes)}</span>
                <span>{formatBytes(user.storage_quota_bytes)}</span>
              </div>
            </div>

            <Link
              href={`/u/${encodeURIComponent(user.username)}`}
              title={t('nav.publicProfile')}
              className="nav-item justify-center lg:justify-start px-0 lg:px-3"
            >
              <Globe className="w-4 h-4 shrink-0" />
              <span className="hidden lg:inline truncate">{t('sidebar.publicProfile', { username: user.username })}</span>
            </Link>
          </div>
        ) : (
          <Link href="/login" title={t('sidebar.loginTitle')} className="btn-secondary w-full px-0 lg:px-4">
            <LogIn className="w-4 h-4 shrink-0" />
            <span className="hidden lg:inline">{t('sidebar.loginOrSignUp')}</span>
          </Link>
        )}
      </div>
    </aside>
  );
};
