'use client';

import { useEffect, useRef, useState } from 'react';
import { CheckCircle2, Loader2, RotateCcw, Sparkles, Square, X } from 'lucide-react';
import { api } from '@/lib/api';
import { MAX_BATCH_AI, runBatchAI, type BatchAIItem } from '@/lib/batch-ai';
import type { Asset } from '@/types';
import { useT } from '@/i18n';

export function BatchAIAnalysis({ assets, onAssetUpdated, onRunningChange, onClose }: {
  assets: Asset[];
  onAssetUpdated: (asset: Asset) => void;
  onRunningChange: (running: boolean) => void;
  onClose: () => void;
}) {
  const t = useT();
  const [items, setItems] = useState<BatchAIItem[]>([]);
  const [skipAnalyzed, setSkipAnalyzed] = useState(true);
  const [running, setRunning] = useState(false);
  const [stopping, setStopping] = useState(false);
  const [error, setError] = useState('');
  const cancelled = useRef(false);
  const locked = useRef(false);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; cancelled.current = true; };
  }, []);

  const start = async (retry = false) => {
    if (locked.current) return;
    const queue: BatchAIItem[] = retry
      ? items.filter((item) => item.status === 'failed' || item.status === 'cancelled').map((item) => ({ ...item, status: 'pending', message: undefined }))
      : Array.from(new Map(assets.map((asset) => [asset.id, asset])).values()).map((asset) => ({
        id: asset.id, name: asset.original_name,
        status: skipAnalyzed && (asset.ai_caption?.trim() || asset.ai_tags?.length) ? 'skipped' : 'pending',
        message: skipAnalyzed && (asset.ai_caption?.trim() || asset.ai_tags?.length) ? t('batchAI.skippedExisting') : undefined,
      }));
    if (!queue.length) { setError(t('batchAI.selectFirst')); return; }
    if (queue.length > MAX_BATCH_AI) { setError(t('batchAI.tooMany', { max: MAX_BATCH_AI })); return; }
    locked.current = true;
    cancelled.current = false;
    setError(''); setStopping(false); setRunning(true); onRunningChange(true);
    if (retry) {
      const retried = new Map(queue.map((item) => [item.id, item]));
      setItems((current) => current.map((item) => retried.get(item.id) || item));
    } else { setItems(queue); }
    try {
      await runBatchAI(queue, (id) => api.aiAnalyzeAsset(id, { requireVision: true }), {
        isCancelled: () => cancelled.current,
        onUpdate: (item) => { if (mounted.current) setItems((current) => current.map((existing) => existing.id === item.id ? item : existing)); },
        onSuccess: (result) => { if (mounted.current) onAssetUpdated(result.asset); },
        messages: {
          tooMany: t('batchAI.tooMany', { max: MAX_BATCH_AI }),
          stopped: t('batchAI.stopped'),
          analyzing: t('batchAI.analyzingMsg'),
          saved: t('batchAI.saved'),
          failed: t('batchAI.failedMsg'),
          unavailable: t('batchAI.unavailable'),
        },
      });
    } catch (e) { if (mounted.current) setError(e instanceof Error ? e.message : t('batchAI.batchFailed')); }
    finally {
      locked.current = false;
      if (mounted.current) { setRunning(false); setStopping(false); onRunningChange(false); }
    }
  };

  const count = (status: BatchAIItem['status']) => items.filter((item) => item.status === status).length;
  const finished = count('success') + count('failed') + count('skipped') + count('cancelled');
  const retryCount = count('failed') + count('cancelled');
  const statusText = { pending: t('batchAI.status.pending'), analyzing: t('batchAI.status.analyzing'), success: t('batchAI.status.success'), failed: t('batchAI.status.failed'), skipped: t('batchAI.status.skipped'), cancelled: t('batchAI.status.cancelled') };

  return <section aria-label={t('batchAI.title')} className="scroll-mt-24 card card-pad space-y-4 text-xs">
    <div className="flex items-center justify-between gap-3">
      <h2 className="section-title"><span className="icon-tile w-8 h-8 rounded-lg"><Sparkles className="w-4 h-4" /></span>{t('batchAI.title')}</h2>
      <button type="button" disabled={running} onClick={onClose} aria-label={t('batchAI.close')} className="btn-icon -mr-1.5"><X className="w-4 h-4" /></button>
    </div>
    <p className="section-desc !text-xs">{t('batchAI.desc', { max: MAX_BATCH_AI })}</p>
    <div className="flex flex-wrap gap-2 sm:gap-3 items-center">
      <label className="flex items-center gap-2 min-h-[2.5rem] mr-auto sm:mr-0 cursor-pointer text-neutral-600 dark:text-neutral-300"><input type="checkbox" className="w-4 h-4 rounded" checked={skipAnalyzed} disabled={running} onChange={(e) => setSkipAnalyzed(e.target.checked)} />{t('batchAI.skipAnalyzed')}</label>
      <button type="button" disabled={running || assets.length === 0 || assets.length > MAX_BATCH_AI} onClick={() => void start()} className="btn-primary w-full sm:w-auto">{t('batchAI.analyzeSelected', { count: assets.length })}</button>
      {!running && retryCount > 0 && <button type="button" onClick={() => void start(true)} className="btn-secondary w-full sm:w-auto whitespace-normal"><RotateCcw className="w-3.5 h-3.5" />{t('batchAI.retry', { count: retryCount })}</button>}
      {running && <button type="button" disabled={stopping} onClick={() => { cancelled.current = true; setStopping(true); }} className="btn-secondary w-full sm:w-auto"><Square className="w-3 h-3" />{stopping ? t('batchAI.stopping') : t('batchAI.stop')}</button>}
    </div>
    {assets.length > MAX_BATCH_AI && <p role="alert" className="rounded-lg px-3 py-2 bg-amber-500/10 ring-1 ring-inset ring-amber-500/20 text-amber-700 dark:text-amber-300">{t('batchAI.overLimit', { count: assets.length, max: MAX_BATCH_AI })}</p>}
    {error && <p role="alert" className="rounded-lg px-3 py-2 bg-rose-500/10 ring-1 ring-inset ring-rose-500/20 text-rose-700 dark:text-rose-300">{error}</p>}
    {items.length > 0 && <>
      <div className="space-y-2">
        <p role="status" aria-live="polite" className="text-neutral-500 dark:text-neutral-400 tabular-nums leading-relaxed">{running ? (stopping ? t('batchAI.stoppingAfterCurrent') : t('batchAI.running')) : t('batchAI.finished')} · {t('batchAI.summary', { done: finished, total: items.length, success: count('success'), failed: count('failed'), skipped: count('skipped'), cancelled: count('cancelled') })}</p>
        <div role="progressbar" aria-label={t('batchAI.progressAria')} aria-valuemin={0} aria-valuemax={items.length} aria-valuenow={finished} className="progress-track"><div className="progress-bar" style={{ width: `${finished / items.length * 100}%` }} /></div>
      </div>
      <ul className="max-h-72 overflow-y-auto overscroll-contain space-y-1.5" aria-label={t('batchAI.resultsAria')}>{items.map((item) => <li key={item.id} className="well p-3 flex items-start gap-2.5">
        {item.status === 'analyzing' ? <Loader2 className="w-4 h-4 animate-spin shrink-0 text-brand-500 dark:text-brand-300" /> : item.status === 'success' ? <CheckCircle2 className="w-4 h-4 text-emerald-500 shrink-0" /> : <span className="w-4 shrink-0" />}
        <div className="min-w-0 flex-1"><p className="font-medium break-all">{item.name}</p>{item.message && <p className={`mt-1 break-words ${item.status === 'failed' ? 'text-red-600 dark:text-red-400' : 'text-neutral-500'}`}>{item.message}</p>}</div>
        <span className={`badge shrink-0 ${item.status === 'success' ? 'badge-success' : item.status === 'failed' ? 'badge-danger' : item.status === 'analyzing' ? 'badge-brand' : ''}`}>{statusText[item.status]}</span>
      </li>)}</ul>
    </>}
    <p className="hint !mt-0">{t('batchAI.footnote')}</p>
  </section>;
}
