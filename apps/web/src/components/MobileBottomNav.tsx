'use client';

import React from 'react';
import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { Image as ImageIcon, FolderKanban, Upload, Compass, BarChart3, User as UserIcon } from 'lucide-react';
import { useAuth } from '@/context/AuthContext';
import { useT } from '@/i18n';

interface MobileBottomNavProps {
  onOpenUpload: () => void;
}

export const MobileBottomNav: React.FC<MobileBottomNavProps> = ({ onOpenUpload }) => {
  const { user } = useAuth();
  const pathname = usePathname();
  const t = useT();

  const leftItems = user
    ? [
        { to: '/gallery', label: t('nav.galleryShort'), icon: ImageIcon },
        { to: '/albums', label: t('nav.albumsShort'), icon: FolderKanban },
      ]
    : [{ to: '/explore', label: t('nav.exploreShort'), icon: Compass }];

  const rightItems = user
    ? [
        { to: '/explore', label: t('nav.exploreShort'), icon: Compass },
        { to: '/analytics', label: t('nav.analyticsShort'), icon: BarChart3 },
      ]
    : [{ to: '/login', label: t('nav.login'), icon: UserIcon }];

  const renderItem = (item: { to: string; label: string; icon: React.ComponentType<{ className?: string }> }) => {
    const active = pathname.startsWith(item.to);
    const Icon = item.icon;
    return (
      <Link
        key={item.to}
        href={item.to}
        aria-current={active ? 'page' : undefined}
        className={`relative flex-1 min-w-0 h-full flex flex-col items-center justify-center gap-1 rounded-xl text-3xs font-medium transition-colors ${
          active
            ? 'text-brand-600 dark:text-brand-300'
            : 'text-neutral-400 dark:text-neutral-500 active:text-neutral-700 dark:active:text-neutral-200'
        }`}
      >
        <span
          className={`flex items-center justify-center w-11 h-7 rounded-full transition-colors ${
            active ? 'bg-brand-500/10 dark:bg-brand-400/15' : ''
          }`}
        >
          <Icon className="w-5 h-5" />
        </span>
        <span className="truncate max-w-full">{item.label}</span>
      </Link>
    );
  };

  return (
    <nav
      aria-label={t('sidebar.mainNav')}
      className="md:hidden fixed bottom-0 inset-x-0 z-40 pb-safe-0 px-safe bg-white/85 dark:bg-[#0D0D12]/85 backdrop-blur-xl backdrop-saturate-150 border-t border-black/[0.07] dark:border-white/[0.08] shadow-[0_-8px_24px_-12px_rgba(0,0,0,0.18)]"
    >
      <div className="h-16 max-w-md mx-auto px-2 flex items-stretch justify-between py-1.5">
        {leftItems.map(renderItem)}

        <div className="flex-1 min-w-0 flex items-start justify-center">
          <button
            onClick={onOpenUpload}
            className="-mt-6 w-14 h-14 rounded-full bg-brand-gradient text-white shadow-glow flex items-center justify-center active:scale-95 transition-transform ring-4 ring-canvas dark:ring-canvas-dark"
            aria-label={t('sidebar.upload')}
          >
            <Upload className="w-6 h-6" />
          </button>
        </div>

        {rightItems.map(renderItem)}
      </div>
    </nav>
  );
};
