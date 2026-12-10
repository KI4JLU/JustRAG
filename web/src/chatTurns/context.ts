import { createContext, useCallback, useContext, useSyncExternalStore } from 'react';
import { ChatTurnStore } from './store';

export const ChatTurnContext = createContext<ChatTurnStore | null>(null);
export const useChatTurns = () => useContext(ChatTurnContext);

export function useChatTurnMarker(chatId: string | null) {
  const store = useChatTurns();
  const subscribe = useCallback((listener: () => void) => {
    if (store && chatId) return store.subscribeMarker(chatId, listener);
    return () => {};
  }, [store, chatId]);
  const snapshot = useCallback(() => chatId ? store?.marker(chatId) : undefined, [store, chatId]);
  return useSyncExternalStore(subscribe, snapshot);
}
