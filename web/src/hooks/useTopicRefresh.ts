import { useEffect, useEffectEvent } from 'react';

/**
 * Reads a chat's topic again when the chat opens (another `chatId` on the
 * same topic too), when an answer ended (`busy` turned false) and when the
 * window is looked at again, so that its chat follows a topic that is taken
 * offline or released meanwhile. `onOpen: false` leaves the first two to a
 * view that reads the topic itself when a chat opens.
 */
export function useTopicRefresh(kbId: string | undefined, refresh: (kbId: string) => void, busy = false, chatId?: string, onOpen = true) {
  const look = useEffectEvent(() => { if (kbId && document.visibilityState === 'visible') refresh(kbId); });
  useEffect(() => { if (!busy && onOpen) look(); }, [kbId, busy, chatId, onOpen]);
  useEffect(() => {
    const onVisible = () => look();
    document.addEventListener('visibilitychange', onVisible);
    return () => document.removeEventListener('visibilitychange', onVisible);
  }, []);
}
