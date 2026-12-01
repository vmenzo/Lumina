'use client';

import { useEffect } from 'react';
import { useRouter } from 'next/navigation';
import { useAuth } from '@/context/AuthContext';
import { LogoMark } from '@/components/Logo';
import { useT } from '@/i18n';

export default function HomePage() {
  const { user, loading } = useAuth();
  const router = useRouter();
  const t = useT();

  useEffect(() => {
    if (!loading) {
      router.replace(user ? '/gallery' : '/explore');
    }
  }, [user, loading, router]);

  return (
    <div className="loading-text py-32 flex flex-col items-center gap-3">
      <LogoMark size={40} className="animate-pulse" />
      {t('shell.entering')}
    </div>
  );
}
