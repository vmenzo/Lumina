'use client';

import React, { useEffect, useMemo, useState } from 'react';
import { useRouter } from 'next/navigation';
import * as Dialog from '@radix-ui/react-dialog';
import { motion, AnimatePresence } from 'motion/react';
import {
  Search, Upload, Image as ImageIcon, FolderKanban, Stamp, KeyRound,
  Trash2, ShieldCheck, Compass, User, Moon, ArrowRight, Palette, Copy, BarChart3, Globe
} from 'lucide-react';
import { api, copyToClipboard } from '@/lib/api';
import type { Album, Asset } from '@/types';
import { useAuth } from '@/context/AuthContext';
import { useTheme } from '@/context/ThemeContext';
import { useToast } from '@/context/ToastContext';
import { useT, type MessageKey } from '@/i18n';

interface CommandPaletteProps {
  open: boolean;
  onClose: () => void;
  onOpenUpload: () => void;
}

const COLOR_FILTERS: { id: string; labelKey: MessageKey; hex: string }[] = [
  { id: 'warm', labelKey: 'commandPalette.colors.warm', hex: '#ef4444' },
  { id: 'amber', labelKey: 'commandPalette.colors.amber', hex: '#f59e0b' },
  { id: 'green', labelKey: 'commandPalette.colors.green', hex: '#10b981' },
  { id: 'blue', labelKey: 'commandPalette.colors.blue', hex: '#3b82f6' },
  { id: 'violet', labelKey: 'commandPalette.colors.violet', hex: '#8b5cf6' },
  { id: 'mono', labelKey: 'commandPalette.colors.mono', hex: '#71717a' },
];

export const CommandPalette: React.FC<CommandPaletteProps> = ({ open, onClose, onOpenUpload }) => {
  const [query, setQuery] = useState('');
  const [albums, setAlbums] = useState<Album[]>([]);
  const [matchedAssets, setMatchedAssets] = useState<Asset[]>([]);
  const router = useRouter();
  const { user } = useAuth();
  const { toggle } = useTheme();
  const { toast } = useToast();
  const t = useT();

  useEffect(() => {
    if (open && user) {
      api.listAlbums().then((r) => setAlbums(r.albums || [])).catch(() => {});
    }
  }, [open, user]);

  useEffect(() => {
    if (!open || !user || !query.trim()) {
      setMatchedAssets([]);
      return;
    }
    const timer = setTimeout(() => {
      api.listAssets({ q: query.trim(), limit: '5' }).then((r) => setMatchedAssets(r.assets || [])).catch(() => {});
    }, 180);
    return () => clearTimeout(timer);
  }, [query, open, user]);

  const commands = useMemo(() => {
    const list = [
      { id: 'upload', label: t('commandPalette.upload'), icon: Upload, action: () => onOpenUpload() },
      { id: 'explore', label: t('commandPalette.explore'), icon: Compass, action: () => router.push('/explore') },
      { id: 'theme', label: t('commandPalette.theme'), icon: Moon, action: () => toggle() },
    ];
    if (user) {
      list.unshift(
        { id: 'gallery', label: t('commandPalette.gallery'), icon: ImageIcon, action: () => router.push('/gallery') },
        { id: 'albums', label: t('commandPalette.albums'), icon: FolderKanban, action: () => router.push('/albums') },
        { id: 'analytics', label: t('nav.analytics'), icon: BarChart3, action: () => router.push('/analytics') },
        { id: 'public_profile', label: t('commandPalette.publicProfile'), icon: Globe, action: () => router.push(`/u/${encodeURIComponent(user.username)}`) },
        { id: 'watermarks', label: t('commandPalette.watermarks'), icon: Stamp, action: () => router.push('/watermarks') },
        { id: 'tokens', label: t('commandPalette.tokens'), icon: KeyRound, action: () => router.push('/tokens') },
        { id: 'trash', label: t('commandPalette.trash'), icon: Trash2, action: () => router.push('/trash') },
        { id: 'profile', label: t('commandPalette.profile'), icon: User, action: () => router.push('/profile') },
      );
      if (user.role === 'admin') {
        list.push({ id: 'admin', label: t('nav.admin'), icon: ShieldCheck, action: () => router.push('/admin') });
      }
    }
    if (!query.trim()) return list;
    const q = query.toLowerCase();
    return list.filter((c) => c.label.toLowerCase().includes(q) || c.id.includes(q));
  }, [query, user, router, onOpenUpload, toggle, t]);

  return (
    <Dialog.Root open={open} onOpenChange={(v) => !v && onClose()}>
      <AnimatePresence>
        {open && (
          <Dialog.Portal forceMount>
            <Dialog.Overlay asChild>
              <motion.div
                initial={{ opacity: 0 }}
                animate={{ opacity: 1 }}
                exit={{ opacity: 0 }}
                className="overlay z-[100]"
              />
            </Dialog.Overlay>
            <Dialog.Content asChild>
              <div className="fixed inset-0 z-[101] flex items-start justify-center pt-[max(0.75rem,calc(env(safe-area-inset-top)+0.5rem))] sm:pt-[max(14dvh,calc(env(safe-area-inset-top)+1.5rem))] pl-[max(0.75rem,env(safe-area-inset-left))] pr-[max(0.75rem,env(safe-area-inset-right))] sm:px-4 pointer-events-none">
                <motion.div
                  initial={{ opacity: 0, scale: 0.97, y: -8 }}
                  animate={{ opacity: 1, scale: 1, y: 0 }}
                  exit={{ opacity: 0, scale: 0.97, y: -8 }}
                  transition={{ duration: 0.16, ease: 'easeOut' }}
                  className="pointer-events-auto w-full max-w-xl max-h-[calc(100dvh-env(safe-area-inset-top)-var(--bottom-nav-h)-1.5rem)] sm:max-h-[min(36rem,80dvh)] flex flex-col rounded-sheet bg-white/95 dark:bg-[#141418]/95 backdrop-blur-2xl border border-black/[0.08] dark:border-white/[0.08] shadow-float dark:shadow-float-dark overflow-hidden"
                >
                  <Dialog.Title className="sr-only">{t('commandPalette.title')}</Dialog.Title>
                  <div className="shrink-0 flex items-center gap-3 pl-4 pr-3 h-14 border-b border-black/[0.06] dark:border-white/[0.07]">
                    <Search className="w-4 h-4 shrink-0 text-brand-500 dark:text-brand-300" />
                    <input
                      autoFocus
                      value={query}
                      onChange={(e) => setQuery(e.target.value)}
                      placeholder={t('commandPalette.placeholder')}
                      className="flex-1 min-w-0 bg-transparent text-sm outline-none placeholder:text-neutral-400"
                    />
                    <kbd className="kbd hidden sm:inline-flex shrink-0">ESC</kbd>
                    <button type="button" onClick={onClose} className="sm:hidden btn-ghost btn-sm -mr-1 shrink-0">
                      {t('common.cancel')}
                    </button>
                  </div>

                  {/* Color Swatch Filter Bar */}
                  {user && (
                    <div className="shrink-0 px-4 py-2 border-b border-black/[0.05] dark:border-white/[0.06] flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 text-2xs">
                      <span className="text-neutral-400 flex items-center gap-1.5 shrink-0">
                        <Palette className="w-3.5 h-3.5" /> {t('commandPalette.colorFilter')}
                      </span>
                      <div className="flex flex-wrap items-center gap-0.5 -mr-1.5">
                        {COLOR_FILTERS.map((cf) => (
                          <button
                            key={cf.id}
                            onClick={() => {
                              onClose();
                              router.push(`/gallery?color=${cf.id}`);
                            }}
                            title={t(cf.labelKey)}
                            aria-label={t(cf.labelKey)}
                            className="group/sw w-8 h-8 rounded-full flex items-center justify-center hover:bg-black/[0.05] dark:hover:bg-white/[0.07] transition-colors"
                          >
                            <span
                              className="w-5 h-5 rounded-full ring-1 ring-inset ring-black/10 dark:ring-white/20 transition-transform group-hover/sw:scale-110"
                              style={{ backgroundColor: cf.hex }}
                            />
                          </button>
                        ))}
                      </div>
                    </div>
                  )}

                  <div className="flex-1 min-h-0 overflow-y-auto overscroll-contain p-2 space-y-2">
                    {/* Live Image Search Results */}
                    {matchedAssets.length > 0 && (
                      <div className="space-y-1">
                        <div className="px-3 pt-1.5 pb-1 eyebrow">{t('commandPalette.matchedImages')}</div>
                        {matchedAssets.map((a) => (
                          <div
                            key={a.id}
                            onClick={() => {
                              onClose();
                              router.push(`/gallery?q=${encodeURIComponent(a.short_code)}`);
                            }}
                            className="flex items-center justify-between gap-2 min-h-[3rem] px-3 py-1.5 rounded-xl hover:bg-brand-500/[0.07] dark:hover:bg-brand-400/10 cursor-pointer text-xs transition-colors"
                          >
                            <div className="flex items-center gap-2.5 min-w-0">
                              <img src={a.thumb_url || a.direct_url} alt={a.original_name} className="w-9 h-9 rounded-lg object-cover shrink-0 ring-1 ring-black/[0.06] dark:ring-white/[0.08]" />
                              <div className="min-w-0">
                                <div className="font-medium truncate">{a.original_name}</div>
                                <div className="text-3xs font-mono text-neutral-400 truncate">{a.width}×{a.height} · {a.short_code}</div>
                              </div>
                            </div>
                            <button
                              onClick={(e) => {
                                e.stopPropagation();
                                copyToClipboard(a.share_url).then((ok) =>
                                  toast(ok ? t('commandPalette.shareCopied') : t('common.copyFailed'), ok ? 'success' : 'error')
                                );
                              }}
                              className="btn-secondary btn-sm min-h-[2rem] px-2.5 !text-3xs shrink-0"
                            >
                              <Copy className="w-3 h-3" /> {t('commandPalette.shareLink')}
                            </button>
                          </div>
                        ))}
                      </div>
                    )}

                    {/* Quick Jump Albums */}
                    {albums.length > 0 && !query.trim() && (
                      <div className="space-y-1">
                        <div className="px-3 pt-1.5 pb-1 eyebrow">{t('commandPalette.jumpToAlbum')}</div>
                        <div className="flex flex-wrap gap-1.5 px-2 pb-1">
                          {albums.slice(0, 6).map((al) => (
                            <button
                              key={al.id}
                              onClick={() => {
                                onClose();
                                router.push(`/gallery?album_id=${al.id}`);
                              }}
                              className="chip max-w-full truncate"
                            >
                              {al.title}
                            </button>
                          ))}
                        </div>
                      </div>
                    )}

                    {/* Commands */}
                    <div className="space-y-0.5">
                      {commands.map((cmd) => (
                        <button
                          key={cmd.id}
                          onClick={() => {
                            onClose();
                            cmd.action();
                          }}
                          className="w-full min-h-[2.75rem] flex items-center justify-between gap-2 px-3 py-2 rounded-xl text-xs font-medium text-neutral-700 dark:text-neutral-200 hover:bg-brand-500/[0.07] dark:hover:bg-brand-400/10 hover:text-neutral-900 dark:hover:text-white focus-visible:bg-brand-500/[0.07] transition-colors text-left group"
                        >
                          <span className="flex items-center gap-2.5 min-w-0">
                            <span className="w-7 h-7 rounded-lg flex items-center justify-center shrink-0 bg-black/[0.04] dark:bg-white/[0.06] text-neutral-500 dark:text-neutral-400 group-hover:bg-brand-500/15 group-hover:text-brand-600 dark:group-hover:text-brand-300 transition-colors">
                              <cmd.icon className="w-4 h-4" />
                            </span>
                            <span className="truncate">{cmd.label}</span>
                          </span>
                          <ArrowRight className="w-3.5 h-3.5 shrink-0 text-brand-500 dark:text-brand-300 opacity-0 group-hover:opacity-100 transition-opacity" />
                        </button>
                      ))}
                    </div>
                  </div>
                </motion.div>
              </div>
            </Dialog.Content>
          </Dialog.Portal>
        )}
      </AnimatePresence>
    </Dialog.Root>
  );
};
