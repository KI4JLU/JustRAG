import { useEffect } from 'react';

export function useVisibleTurnRead(openingChat: boolean, markShownTurnRead?: (signal: AbortSignal) => void) {
  useEffect(() => {
    if (openingChat || !markShownTurnRead) return;
    let controller: AbortController | undefined;
    const updateRead = () => {
      controller?.abort();
      if (document.visibilityState === 'hidden') return;
      controller = new AbortController();
      markShownTurnRead(controller.signal);
    };
    updateRead();
    document.addEventListener('visibilitychange', updateRead);
    return () => {
      document.removeEventListener('visibilitychange', updateRead);
      controller?.abort();
    };
  }, [openingChat, markShownTurnRead]);
}
