'use client';

import React from 'react';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import * as DropdownMenu from '@radix-ui/react-dropdown-menu';
import {
  Image as ImageIcon, Compass, FolderKanban, Stamp, KeyRound,
  Trash2, ShieldCheck, Upload, Sun, Moon, Search, User as UserIcon, LogOut, BarChart3, Globe
} from 'lucide-react';
import { useAuth } from '@/context/AuthContext';
import { useTheme } from '@/context/ThemeContext';
import { LogoMark } from '@/components/Logo';
import { LanguageMenuButton, LanguageMenuItems } from '@/components/LanguageSwitcher';
import { useT } from '@/i18n';

interface NavbarProps {
  onOpenUpload: () => void;
  onOpenCommand: () => void;
}

export const Navbar: React.FC<NavbarProps> = ({ onOpenUpload, onOpenCommand }) => {
  const { user, logout } = useAuth();
  const { dark, toggle } = useTheme();
  const router = useRouter();
  const t = useT();

  const mobileNavItems = user
    ? [
        { to: '/gallery', label: t('nav.gallery'), icon: ImageIcon },
        { to: '/albums', label: t('nav.albums'), icon: FolderKanban },
        { to: '/analytics', label: t('nav.analytics'), icon: BarChart3 },
        { to: '/watermarks', label: t('nav.watermarks'), icon: Stamp },
        { to: '/tokens', label: t('nav.tokens'), icon: KeyRound },
        { to: '/trash', label: t('nav.trash'), icon: Trash2 },
        ...(user.role === 'admin' ? [{ to: '/admin', label: t('nav.admin'), icon: ShieldCheck }] : []),
        { to: '/explore', label: t('nav.explore'), icon: Compass },
      ]
    : [{ to: '/explore', label: t('nav.explore'), icon: Compass }];

  return (
    <header className="h-14 sm:h-16 px-4 sm:px-6 lg:px-8 flex items-center justify-between gap-2 sm:gap-3">
      {/* Mobile Brand (hidden on md+ where Sidebar shows Brand) */}
      <Link href={user ? '/gallery' : '/explore'} className="flex md:hidden items-center gap-2 shrink-0 rounded-xl" aria-label={t('nav.homeAria')}>
        <LogoMark size={28} />
        <span className="hidden min-[380px]:inline font-semibold tracking-tight text-sm text-neutral-900 dark:text-white">Lumina</span>
      </Link>

      {/* Global Search Trigger */}
      <button
        onClick={onOpenCommand}
        aria-label={t('common.search')}
        className="group flex-1 min-w-0 max-w-md flex items-center justify-between gap-2 h-10 pl-3.5 pr-2 rounded-xl bg-black/[0.035] dark:bg-white/[0.05] hover:bg-black/[0.06] dark:hover:bg-white/[0.08] border border-black/[0.06] dark:border-white/[0.07] text-xs text-neutral-500 dark:text-neutral-400 transition-colors"
      >
        <span className="flex items-center gap-2 min-w-0">
          <Search className="w-4 h-4 sm:w-3.5 sm:h-3.5 shrink-0 group-hover:text-brand-500 transition-colors" />
          <span className="truncate">{t('shell.searchPrefix')}<span className="hidden min-[400px]:inline">{t('shell.searchSuffix')}</span>…</span>
        </span>
        <kbd className="kbd hidden sm:inline-flex shrink-0">⌘K</kbd>
      </button>

      {/* Right Utility Actions */}
      <div className="flex items-center gap-1 sm:gap-1.5 shrink-0">
        <button onClick={onOpenUpload} className="btn-primary btn-sm hidden sm:inline-flex md:hidden">
          <Upload className="w-3.5 h-3.5" />
          <span>{t('common.upload')}</span>
        </button>

        {!user && <LanguageMenuButton />}

        <button onClick={toggle} className="btn-icon" title={t('shell.toggleTheme')} aria-label={t('shell.toggleTheme')}>
          {dark ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
        </button>

        {user ? (
          <DropdownMenu.Root>
            <DropdownMenu.Trigger asChild>
              <button
                aria-label={t('shell.accountMenu')}
                className="flex items-center gap-2 min-h-[2.5rem] pl-1 pr-1 sm:pr-2.5 rounded-xl hover:bg-black/[0.05] dark:hover:bg-white/[0.06] data-[state=open]:bg-black/[0.05] dark:data-[state=open]:bg-white/[0.06] text-xs font-medium outline-none focus-visible:ring-2 focus-visible:ring-brand-500/60 transition-colors"
              >
                <span className="w-8 h-8 rounded-full p-[1.5px] bg-brand-gradient shrink-0">
                  <span className="w-full h-full rounded-full bg-white dark:bg-[#131318] text-brand-700 dark:text-brand-200 flex items-center justify-center font-semibold uppercase text-xs">
                    {user.username[0]}
                  </span>
                </span>
                <span className="hidden sm:inline max-w-[9rem] truncate text-neutral-700 dark:text-neutral-200">{user.username}</span>
              </button>
            </DropdownMenu.Trigger>
            <DropdownMenu.Portal>
              <DropdownMenu.Content
                sideOffset={8}
                align="end"
                collisionPadding={12}
                className="menu w-[min(16rem,calc(100vw-1.5rem))] max-h-[calc(100dvh-var(--topbar-h)-var(--bottom-nav-h)-2rem)] overflow-y-auto"
              >
                <div className="flex items-center gap-2.5 px-2.5 pt-1.5 pb-2.5 mb-1 border-b border-black/[0.06] dark:border-white/[0.07]">
                  <span className="w-8 h-8 rounded-full bg-brand-gradient text-white flex items-center justify-center font-semibold uppercase text-xs shrink-0">
                    {user.username[0]}
                  </span>
                  <span className="min-w-0">
                    <span className="block truncate text-xs font-semibold text-neutral-900 dark:text-white">{user.username}</span>
                    <span className="block text-3xs uppercase tracking-wider text-neutral-400">{user.role}</span>
                  </span>
                </div>
                <div className="md:hidden">
                  {mobileNavItems.map((item) => (
                    <DropdownMenu.Item key={item.to} onSelect={() => router.push(item.to)} className="menu-item">
                      <item.icon className="w-4 h-4 text-neutral-400" />
                      <span>{item.label}</span>
                    </DropdownMenu.Item>
                  ))}
                  <DropdownMenu.Separator className="my-1 h-px bg-black/[0.06] dark:bg-white/[0.07]" />
                </div>
                <DropdownMenu.Item onSelect={() => router.push(`/u/${encodeURIComponent(user.username)}`)} className="menu-item">
                  <Globe className="w-4 h-4 text-neutral-400" />
                  <span>{t('nav.publicProfile')}</span>
                </DropdownMenu.Item>
                <DropdownMenu.Item onSelect={() => router.push('/profile')} className="menu-item">
                  <UserIcon className="w-4 h-4 text-neutral-400" />
                  <span>{t('nav.profile')}</span>
                </DropdownMenu.Item>
                <DropdownMenu.Separator className="my-1 h-px bg-black/[0.06] dark:bg-white/[0.07]" />
                <LanguageMenuItems />
                <DropdownMenu.Separator className="my-1 h-px bg-black/[0.06] dark:bg-white/[0.07]" />
                <DropdownMenu.Item
                  onSelect={async () => {
                    await logout();
                    router.push('/login');
                  }}
                  className="menu-item text-rose-600 dark:text-rose-400 data-[highlighted]:bg-rose-500/10 dark:data-[highlighted]:bg-rose-500/10 hover:bg-rose-500/10 dark:hover:bg-rose-500/10"
                >
                  <LogOut className="w-4 h-4" />
                  <span>{t('nav.logout')}</span>
                </DropdownMenu.Item>
              </DropdownMenu.Content>
            </DropdownMenu.Portal>
          </DropdownMenu.Root>
        ) : (
          <Link href="/login" className="btn-secondary btn-sm">
            <UserIcon className="w-3.5 h-3.5" />
            <span>{t('nav.login')}</span>
          </Link>
        )}
      </div>
    </header>
  );
};
