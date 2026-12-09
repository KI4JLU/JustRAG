import { useEffect } from 'react';
import { useChatHistory } from '../../contexts/ChatHistoryContext';

/**
 * The desktop app's menu commands for the current view. Today one:
 * „Neuer Chat" (⌘N / Ctrl+N), which does what the sidebar's row does. The
 * host owns the shortcut — a browser keeps ⌘N for a new window, so the
 * website has none — and reports it through the bridge; in a browser the
 * bridge does not exist and this renders and does nothing.
 */
export function DesktopMenuCommands() {
  const { newChat } = useChatHistory();
  useEffect(
    () => newChat ? window.nativeShell?.onNewChat?.(newChat) : undefined,
    [newChat],
  );
  return null;
}
