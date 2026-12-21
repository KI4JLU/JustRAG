import { useEffect, useEffectEvent } from 'react';

/** A topic read this recently is not read again when a chat opens. */
const RECENT_READ_MS = 5000;

/**
 * Reads a chat's topic again when the chat opens (another `chatId` on the
 * same topic too), when an answer ended (`busy` turned false) and when the
 * window is looked at again, so that its chat follows a topic that is taken
 * offline or released meanwhile. Opening skips a topic read just before
 * (the route opened it).
 */
export function useTopicRefresh(kbId: string | undefined, refresh: (kbId: string, maxAgeMs?: number) => void, busy = false, chatId?: string) {
  const look = useEffectEvent((maxAgeMs: number) => { if (kbId && document.visibilityState === 'visible') refresh(kbId, maxAgeMs); });
  useEffect(() => { if (!busy) look(RECENT_READ_MS); }, [kbId, busy, chatId]);
  useEffect(() => {
    const onVisible = () => look(0);
    document.addEventListener('visibilitychange', onVisible);
    return () => document.removeEventListener('visibilitychange', onVisible);
  }, []);
}
