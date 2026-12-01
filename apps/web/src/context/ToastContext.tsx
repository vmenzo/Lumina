'use client';

import React, { createContext, useCallback, useContext, useMemo, useState } from 'react';
import { AnimatePresence, motion } from 'motion/react';
import { CheckCircle2, AlertCircle, Info } from 'lucide-react';

type ToastType = 'success' | 'error' | 'info';
interface ToastItem {
  id: number;
  message: string;
  type: ToastType;
}

const ToastContext = createContext<{ toast: (msg: string, type?: ToastType) => void }>({ toast: () => {} });

export const ToastProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [items, setItems] = useState<ToastItem[]>([]);

  const toast = useCallback((message: string, type: ToastType = 'success') => {
    const id = Date.now() + Math.random();
    setItems((prev) => [...prev, { id, message, type }]);
    setTimeout(() => setItems((prev) => prev.filter((x) => x.id !== id)), 3200);
  }, []);

  const ctxVal = useMemo(() => ({ toast }), [toast]);
  return (
    <ToastContext.Provider value={ctxVal}>
      {children}
      <div
        aria-live="polite"
        className="fixed bottom-float right-float left-3 sm:left-auto z-[120] flex flex-col items-center sm:items-end gap-2 pointer-events-none"
      >
        <AnimatePresence>
          {items.map((t) => (
            <motion.div
              key={t.id}
              initial={{ opacity: 0, y: 12, scale: 0.96 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={{ opacity: 0, y: 8, scale: 0.96 }}
              transition={{ duration: 0.18, ease: 'easeOut' }}
              role={t.type === 'error' ? 'alert' : 'status'}
              className="pointer-events-auto max-w-[min(26rem,100%)] flex items-start gap-2.5 pl-3 pr-4 py-2.5 rounded-2xl shadow-float dark:shadow-float-dark border text-xs font-medium leading-relaxed backdrop-blur-xl bg-white/95 dark:bg-[#17171C]/95 border-black/[0.06] dark:border-white/[0.08] text-neutral-900 dark:text-neutral-100"
            >
              <span
                className={`mt-px w-5 h-5 rounded-full flex items-center justify-center shrink-0 ${
                  t.type === 'success'
                    ? 'bg-emerald-500/[0.12] text-emerald-500'
                    : t.type === 'error'
                    ? 'bg-rose-500/[0.12] text-rose-500'
                    : 'bg-brand-500/[0.12] text-brand-500 dark:text-brand-300'
                }`}
              >
                {t.type === 'success' && <CheckCircle2 className="w-3.5 h-3.5" />}
                {t.type === 'error' && <AlertCircle className="w-3.5 h-3.5" />}
                {t.type === 'info' && <Info className="w-3.5 h-3.5" />}
              </span>
              <span className="min-w-0 break-words">{t.message}</span>
            </motion.div>
          ))}
        </AnimatePresence>
      </div>
    </ToastContext.Provider>
  );
};

export const useToast = () => useContext(ToastContext);
