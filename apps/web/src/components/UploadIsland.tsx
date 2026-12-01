'use client';

import React from 'react';
import { motion, AnimatePresence } from 'motion/react';
import { CheckCircle2, Zap, X, Maximize2, Loader2 } from 'lucide-react';
import type { Asset } from '@/types';
import { useT } from '@/i18n';

export interface IslandUploadItem {
  id: string;
  name: string;
  pct: number;
  stage: string;
  done: boolean;
  instant?: boolean;
  error?: string;
  asset?: Asset;
}

interface UploadIslandProps {
  items: IslandUploadItem[];
  onClearDone: () => void;
  onExpandStudio: () => void;
}

export const UploadIsland: React.FC<UploadIslandProps> = ({ items, onClearDone, onExpandStudio }) => {
  const t = useT();
  if (items.length === 0) return null;

  const activeCount = items.filter((i) => !i.done && !i.error).length;
  const avgPct = Math.round(items.reduce((acc, i) => acc + i.pct, 0) / items.length);

  return (
    <AnimatePresence>
      <motion.div
        initial={{ opacity: 0, y: 20, scale: 0.95 }}
        animate={{ opacity: 1, y: 0, scale: 1 }}
        exit={{ opacity: 0, y: 20, scale: 0.95 }}
        className="dark fixed bottom-float right-float z-[85] w-[calc(100vw-1.5rem-env(safe-area-inset-left)-env(safe-area-inset-right))] max-w-[22rem] rounded-card bg-[#141418]/95 backdrop-blur-2xl border border-white/[0.09] shadow-float-dark text-neutral-100 overflow-hidden"
      >
        <div className="pl-3.5 pr-1.5 py-1.5 flex items-center justify-between gap-2 border-b border-white/[0.07] text-xs">
          <div className="flex items-center gap-2 font-medium min-w-0">
            {activeCount > 0 ? (
              <Loader2 className="w-3.5 h-3.5 shrink-0 animate-spin text-brand-300" />
            ) : (
              <CheckCircle2 className="w-3.5 h-3.5 shrink-0 text-emerald-400" />
            )}
            <span className="truncate">
              {activeCount > 0 ? t('upload.islandActive', { count: activeCount, pct: avgPct }) : t('upload.islandDone', { count: items.length })}
            </span>
          </div>
          <div className="flex items-center shrink-0">
            <button
              onClick={onExpandStudio}
              className="btn-icon"
              title={t('upload.openStudio')}
            >
              <Maximize2 className="w-3.5 h-3.5" />
            </button>
            {activeCount === 0 && (
              <button
                onClick={onClearDone}
                className="btn-icon"
                title={t('upload.collapse')}
              >
                <X className="w-3.5 h-3.5" />
              </button>
            )}
          </div>
        </div>

        <div className="max-h-48 overflow-y-auto overscroll-contain px-3.5 py-3 space-y-2.5 text-2xs">
          {items.slice(0, 5).map((item) => (
            <div key={item.id} className="space-y-1.5">
              <div className="flex items-center justify-between gap-2">
                <span className="truncate text-neutral-200 min-w-0">{item.name}</span>
                <span className={`font-mono tabular-nums flex items-center gap-1 shrink-0 max-w-[45%] truncate ${item.error ? 'text-rose-400' : item.done ? 'text-emerald-400' : 'text-neutral-400'}`}>
                  {item.instant && <Zap className="w-2.5 h-2.5" />}
                  {item.stage}
                </span>
              </div>
              <div className="h-1 rounded-full bg-white/[0.08] overflow-hidden">
                <motion.div
                  initial={{ width: 0 }}
                  animate={{ width: `${item.pct}%` }}
                  className={`h-full rounded-full ${item.error ? 'bg-rose-500' : item.done ? 'bg-emerald-400' : 'bg-brand-gradient'}`}
                />
              </div>
            </div>
          ))}
        </div>
      </motion.div>
    </AnimatePresence>
  );
};
