'use client';

import React, { useCallback, useEffect, useState } from 'react';
import { usePathname, useRouter } from 'next/navigation';
import { UploadCloud, X } from 'lucide-react';
import { MotionConfig } from 'motion/react';
import { AuthProvider, useAuth } from '@/context/AuthContext';
import { ThemeProvider } from '@/context/ThemeContext';
import { ToastProvider } from '@/context/ToastContext';
import { I18nProvider, t as translate, useT } from '@/i18n';
import { Sidebar } from '@/components/Sidebar';
import { Navbar } from '@/components/Navbar';
import { Footer } from '@/components/Footer';
import { MobileBottomNav } from '@/components/MobileBottomNav';
import { UploadStudio } from '@/components/UploadStudio';
import { UploadIsland, type IslandUploadItem } from '@/components/UploadIsland';
import { CommandPalette } from '@/components/CommandPalette';
import { api, directUploadFile } from '@/lib/api';
import { takeSharedPayload } from '@/lib/share-inbox';

export const RefreshContext = React.createContext<{ refreshKey: number; openUpload: () => void }>({
  refreshKey: 0,
  openUpload: () => {},
});

export const useAppRefresh = () => React.useContext(RefreshContext);

export const Protected: React.FC<{ children: React.ReactNode; adminOnly?: boolean }> = ({ children, adminOnly }) => {
  const { user, loading } = useAuth();
  const router = useRouter();
  const t = useT();

  useEffect(() => {
    if (!loading && !user) router.replace('/login');
    if (!loading && user && adminOnly && user.role !== 'admin') router.replace('/gallery');
  }, [loading, user, adminOnly, router]);

  if (loading) return <div className="loading-text">{t('shell.restoringSession')}</div>;
  if (!user || (adminOnly && user.role !== 'admin')) return null;
  return <>{children}</>;
};

const ShellInner: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const pathname = usePathname();
  const t = useT();
  const isAuthPage = pathname === '/login';

  const [uploadOpen, setUploadOpen] = useState(false);
  const [cmdOpen, setCmdOpen] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [islandItems, setIslandItems] = useState<IslandUploadItem[]>([]);
  const [refreshKey, setRefreshKey] = useState(0);
  const [siteMeta, setSiteMeta] = useState<Record<string, unknown>>({});
  const [bannerClosed, setBannerClosed] = useState(false);
  const [sharedFiles, setSharedFiles] = useState<File[]>([]);
  const [sharedUrl, setSharedUrl] = useState('');

  // Pick up images or a link shared into the installed PWA from the OS share sheet.
  useEffect(() => {
    if (isAuthPage) return;
    let cancelled = false;
    takeSharedPayload().then(({ files, url }) => {
      if (cancelled || (files.length === 0 && !url)) return;
      setSharedFiles(files);
      setSharedUrl(url);
      setUploadOpen(true);
    });
    if (window.location.search.includes('shared=1')) {
      const clean = new URL(window.location.href);
      clean.searchParams.delete('shared');
      window.history.replaceState(null, '', clean.pathname + clean.search + clean.hash);
    }
    return () => {
      cancelled = true;
    };
  }, [isAuthPage]);

  const startBackgroundUpload = useCallback((files: File[]) => {
    const valid = files.filter((f) => f.type.startsWith('image/'));
    if (valid.length === 0) return;

    const created: IslandUploadItem[] = valid.map((f) => ({
      id: `${Date.now()}-${Math.random()}`,
      name: f.name,
      pct: 5,
      stage: translate('upload.preparing'),
      done: false,
    }));
    setIslandItems((prev) => [...created, ...prev]);

    valid.forEach(async (file, i) => {
      const id = created[i].id;
      try {
        const res = await directUploadFile(file, {
          engine: 'smart',
          visibility: 'public',
          strip_gps: true,
          onProgress: (pct, stage) => {
            setIslandItems((prev) => prev.map((x) => (x.id === id ? { ...x, pct, stage } : x)));
          },
        });
        setIslandItems((prev) =>
          prev.map((x) =>
            x.id === id
              ? { ...x, pct: 100, done: true, instant: res.instant, asset: res.asset, stage: res.instant ? translate('upload.instantShort') : translate('upload.done') }
              : x
          )
        );
        setRefreshKey((k) => k + 1);
      } catch (err: unknown) {
        const msg = err instanceof Error ? err.message : translate('common.failed');
        setIslandItems((prev) => prev.map((x) => (x.id === id ? { ...x, error: msg, stage: msg } : x)));
      }
    });
  }, []);

  useEffect(() => {
    api.siteInfo().then((r) => setSiteMeta(r.site || {})).catch(() => {});
    if ('serviceWorker' in navigator) {
      navigator.serviceWorker.register('/sw.js').catch(() => {});
    }
    if (isAuthPage) return;

    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setCmdOpen((v) => !v);
      } else if (!e.metaKey && !e.ctrlKey && !e.altKey && e.key.toLowerCase() === 'u') {
        const tag = (e.target as HTMLElement)?.tagName;
        if (tag !== 'INPUT' && tag !== 'TEXTAREA' && tag !== 'SELECT') {
          e.preventDefault();
          setUploadOpen(true);
        }
      }
    };
    const onPaste = (e: ClipboardEvent) => {
      const files = Array.from(e.clipboardData?.files || []).filter((f) => f.type.startsWith('image/'));
      if (files.length > 0) {
        startBackgroundUpload(files);
      }
    };
    window.addEventListener('keydown', onKey);
    window.addEventListener('paste', onPaste);
    return () => {
      window.removeEventListener('keydown', onKey);
      window.removeEventListener('paste', onPaste);
    };
  }, [startBackgroundUpload, isAuthPage]);

  // Clean distraction-free full-viewport layout for /login (no sidebar, search bar, upload button, or bottom nav)
  if (isAuthPage) {
    return (
      <RefreshContext.Provider value={{ refreshKey, openUpload: () => setUploadOpen(true) }}>
        <div className="min-h-[100dvh] flex flex-col pt-safe pb-safe px-safe">{children}</div>
      </RefreshContext.Provider>
    );
  }

  return (
    <RefreshContext.Provider value={{ refreshKey, openUpload: () => setUploadOpen(true) }}>
      <div
        className="min-h-[100dvh] flex px-safe"
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={(e) => {
          if (e.currentTarget === e.target) setDragging(false);
        }}
        onDrop={(e) => {
          e.preventDefault();
          setDragging(false);
          const files = Array.from(e.dataTransfer.files).filter((f) => f.type.startsWith('image/'));
          if (files.length > 0) {
            startBackgroundUpload(files);
          }
        }}
      >
        <Sidebar onOpenUpload={() => setUploadOpen(true)} />

        <div className="flex-1 min-w-0 flex flex-col min-h-[100dvh]">
          <div className="sticky top-0 z-30 pt-safe bg-canvas/80 dark:bg-canvas-dark/80 backdrop-blur-xl backdrop-saturate-150 border-b border-black/[0.06] dark:border-white/[0.07]">
            {Boolean(siteMeta.site_announcement) && !bannerClosed && (
              <div className="relative pl-4 pr-1 py-1 bg-brand-gradient text-white text-xs flex items-center justify-between gap-2">
                <span className="truncate mx-auto font-medium py-1">{String(siteMeta.site_announcement)}</span>
                <button
                  onClick={() => setBannerClosed(true)}
                  aria-label={t('shell.closeAnnouncement')}
                  className="shrink-0 w-8 h-8 rounded-lg flex items-center justify-center text-white/80 hover:text-white hover:bg-white/15 transition-colors"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              </div>
            )}
            <Navbar onOpenUpload={() => setUploadOpen(true)} onOpenCommand={() => setCmdOpen(true)} />
          </div>
          <main className="flex-1 w-full min-w-0">{children}</main>
          <Footer onOpenUpload={() => setUploadOpen(true)} onOpenCommand={() => setCmdOpen(true)} siteIcp={String(siteMeta.site_icp || '')} />
        </div>

        <MobileBottomNav onOpenUpload={() => setUploadOpen(true)} />

        {dragging && (
          <div className="fixed inset-0 z-[90] p-3 sm:p-5 bg-canvas-dark/70 backdrop-blur-md flex pointer-events-none">
            <div className="flex-1 rounded-sheet border-2 border-dashed border-brand-400/60 bg-brand-500/[0.06] flex items-center justify-center">
              <div className="px-8 py-7 rounded-sheet bg-[#141418]/95 border border-white/[0.08] shadow-float-dark text-center space-y-3 text-white">
                <div className="mx-auto w-14 h-14 rounded-2xl bg-brand-gradient shadow-glow flex items-center justify-center">
                  <UploadCloud className="w-7 h-7 text-white" />
                </div>
                <div className="font-semibold text-base">{t('shell.dropToUpload')}</div>
              </div>
            </div>
          </div>
        )}

        <UploadIsland
          items={islandItems}
          onClearDone={() => setIslandItems([])}
          onExpandStudio={() => setUploadOpen(true)}
        />

        <UploadStudio
          open={uploadOpen}
          initialFiles={sharedFiles}
          initialRemoteUrl={sharedUrl}
          onClose={() => {
            setUploadOpen(false);
            setSharedFiles([]);
            setSharedUrl('');
          }}
          onUploaded={() => setRefreshKey((k) => k + 1)}
        />
        <CommandPalette open={cmdOpen} onClose={() => setCmdOpen(false)} onOpenUpload={() => setUploadOpen(true)} />
      </div>
    </RefreshContext.Provider>
  );
};

export const AppShell: React.FC<{ children: React.ReactNode }> = ({ children }) => (
  <MotionConfig reducedMotion="user">
    <I18nProvider>
      <ThemeProvider>
        <ToastProvider>
          <AuthProvider>
            <ShellInner>{children}</ShellInner>
          </AuthProvider>
        </ToastProvider>
      </ThemeProvider>
    </I18nProvider>
  </MotionConfig>
);
