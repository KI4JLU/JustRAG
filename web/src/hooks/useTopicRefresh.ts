import { useEffect, useEffectEvent } from 'react';

/** A topic read this recently is not read again when a chat opens. */
const RECENT_READ_MS = 5000;

/**
 * Reads a chat's topics again when the chat opens (another `chatId` on the
 * same topics too), when an answer ended (`busy` turned false) and when the
 * window is looked at again, so that its chat follows a topic that is taken
 * offline or released meanwhile. Opening skips a topic read just before
 * (the route opened it).
 */
export function useTopicRefresh(kbIds: readonly string[], refresh: (kbId: string, maxAgeMs?: number) => void, busy = false, chatId?: string) {
  const look = useEffectEvent((maxAgeMs: number) => {
    if (document.visibilityState !== 'visible') return;
    for (const id of kbIds) refresh(id, maxAgeMs);
  });
  const key = kbIds.join(',');
  useEffect(() => { if (!busy) look(RECENT_READ_MS); }, [key, busy, chatId]);
  useEffect(() => {
    const onVisible = () => look(0);
    document.addEventListener('visibilitychange', onVisible);
    return () => document.removeEventListener('visibilitychange', onVisible);
  }, []);
}
