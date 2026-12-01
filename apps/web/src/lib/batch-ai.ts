export type BatchAIStatus = 'pending' | 'analyzing' | 'success' | 'failed' | 'skipped' | 'cancelled';

export type BatchAIItem = {
  id: number;
  name: string;
  status: BatchAIStatus;
  message?: string;
};

export const MAX_BATCH_AI = 50;

/** User-facing status texts. Injected by the UI (localised); this module stays
 *  free of app imports so the Node test runner can load it directly. */
export type BatchAIMessages = {
  tooMany: string;
  stopped: string;
  analyzing: string;
  saved: string;
  failed: string;
  unavailable: string;
};

const DEFAULT_MESSAGES: BatchAIMessages = {
  tooMany: `Up to ${MAX_BATCH_AI} images per batch`,
  stopped: 'Stopped before analysis',
  analyzing: 'Analyzing',
  saved: 'Caption and tags saved',
  failed: 'Analysis failed. Try again later.',
  unavailable: 'AI service is temporarily unavailable',
};

// One request at a time avoids bursts and keeps provider charges predictable.
// Cancellation stops queued work; the in-flight request finishes normally.
export async function runBatchAI<T>(
  items: BatchAIItem[],
  analyze: (id: number) => Promise<T>,
  options: {
    isCancelled: () => boolean;
    onUpdate: (item: BatchAIItem) => void;
    onSuccess: (result: T) => void;
    messages?: Partial<BatchAIMessages>;
  },
): Promise<BatchAIItem[]> {
  const msg: BatchAIMessages = { ...DEFAULT_MESSAGES, ...options.messages };
  if (items.length > MAX_BATCH_AI) throw new Error(msg.tooMany);
  const results: BatchAIItem[] = [];
  let stopReason = '';
  for (const original of items) {
    let item: BatchAIItem = { ...original };
    if (item.status === 'skipped') {
      options.onUpdate(item);
    } else if (options.isCancelled() || stopReason) {
      item = { ...item, status: 'cancelled', message: stopReason || msg.stopped };
      options.onUpdate(item);
    } else {
      options.onUpdate({ ...item, status: 'analyzing', message: msg.analyzing });
      try {
        const result = await analyze(item.id);
        options.onSuccess(result);
        item = { ...item, status: 'success', message: msg.saved };
      } catch (error) {
        const failure = error as { message?: string; status?: number; data?: { code?: string } };
        item = { ...item, status: 'failed', message: failure?.message || msg.failed };
        if (failure?.data?.code === 'ai_disabled' || failure?.status === 401) {
          stopReason = failure.message || msg.unavailable;
        }
      }
      options.onUpdate(item);
    }
    results.push(item);
  }
  return results;
}
