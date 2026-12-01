'use client';

import React from 'react';
import { useI18n } from '@/i18n';

interface FooterProps {
  onOpenUpload?: () => void;
  onOpenCommand?: () => void;
  siteIcp?: string;
}

export const Footer: React.FC<FooterProps> = ({ siteIcp }) => {
  const { rich } = useI18n();
  return (
    <footer className="mt-auto border-t border-black/[0.05] dark:border-white/[0.06] pb-nav md:pb-[env(safe-area-inset-bottom)]">
      <div className="max-w-[1680px] mx-auto px-4 sm:px-6 lg:px-8 min-h-12 py-3 flex items-center justify-center md:justify-between gap-3 text-2xs text-neutral-400 dark:text-neutral-500">
        <span className="truncate">{siteIcp || `© ${new Date().getFullYear()} Lumina`}</span>
        <span className="hidden md:inline-flex items-center gap-1.5">
          {rich('shell.shortcutHint', { u: <kbd className="kbd">U</kbd>, k: <kbd className="kbd">⌘K</kbd> })}
        </span>
      </div>
    </footer>
  );
};
