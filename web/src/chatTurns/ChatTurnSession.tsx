import { useEffect, useState, type ReactNode } from 'react';
import { ChatTurnContext } from './context';
import { ChatTurnStore } from './store';

export function ChatTurnSession({ children }: { children: ReactNode }) {
  const [store] = useState(() => new ChatTurnStore());
  useEffect(() => () => store.disconnect(), [store]);
  return <ChatTurnContext.Provider value={store}>{children}</ChatTurnContext.Provider>;
}
