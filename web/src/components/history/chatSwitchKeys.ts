import { useEffect, useRef, type RefObject } from 'react';

/**
 * Option+↑/↓ (macOS) or Alt+↑/↓ (Windows, Linux) opens the chat above or
 * below the open one, in the order the history list shows them.
 *
 * It applies in the composer too, so the shortcut wins over macOS's
 * Option+↑/↓ paragraph jump there; Cmd+↑/↓ still reaches the start and end of
 * the draft. Every other text field, and widgets with their own arrow keys
 * (the search combobox opens its list on Alt+↓), keep the key. An open dialog
 * gets it too.
 */
export const CHAT_SWITCH_KEYSHORTCUTS = 'Alt+ArrowUp Alt+ArrowDown';

export type ChatSwitchDirection = 'up' | 'down';

export function chatSwitchDirection(e: KeyboardEvent): ChatSwitchDirection | null {
  // A held key would walk the whole list, one load and one history entry per repeat.
  if (!e.altKey || e.ctrlKey || e.metaKey || e.shiftKey || e.isComposing || e.repeat) return null;
  if (e.key === 'ArrowUp') return 'up';
  if (e.key === 'ArrowDown') return 'down';
  return null;
}

/**
 * The chat to open, or null at either end (no wrap-around). A new chat that
 * is not in the list yet sits above the newest one, so ↓ opens the newest; a
 * chat the list does not show (opened from search) has no neighbours.
 */
export function chatSwitchTarget(ids: readonly string[], activeId: string | null, dir: ChatSwitchDirection): string | null {
  if (activeId === null) return dir === 'down' ? ids[0] ?? null : null;
  const i = ids.indexOf(activeId);
  if (i < 0) return null;
  return ids[dir === 'up' ? i - 1 : i + 1] ?? null;
}

const OWN_ARROW_ROLES = '[role="combobox"], [role="listbox"], [role="menu"], [role="menubar"], [role="menuitem"], [role="option"], [role="slider"], [role="spinbutton"], [role="tablist"], [role="tree"], [role="grid"]';
const OPEN_DIALOG = '[role="dialog"], [role="alertdialog"], [aria-modal="true"], dialog[open]';

export function dialogOpen(): boolean {
  return document.querySelector(OPEN_DIALOG) !== null;
}

/** False where the key belongs to someone else: an open dialog, a text field other than the composer. */
export function chatSwitchAllowed(target: EventTarget | null, composer: Element | null): boolean {
  if (dialogOpen()) return false;
  if (!(target instanceof Element) || target === composer) return true;
  if (target.closest('input, textarea, select, [contenteditable]:not([contenteditable="false"])')) return false;
  return !target.closest(OWN_ARROW_ROLES);
}

/**
 * Listens on the window. `ids` gives the list's order when a key is pressed;
 * `onSwitch` receives the target id and opens the chat; `onEdge` hears a press
 * past either end of the list. While `enabled` is false the key passes
 * through untouched.
 */
export function useChatSwitchShortcut(
  ids: () => readonly string[],
  activeId: string | null,
  composer: RefObject<HTMLTextAreaElement | null> | undefined,
  onSwitch: (id: string) => void,
  onEdge: (dir: ChatSwitchDirection) => void,
  enabled: boolean,
) {
  const latest = useRef({ ids, activeId, composer, onSwitch, onEdge, enabled });
  useEffect(() => { latest.current = { ids, activeId, composer, onSwitch, onEdge, enabled }; });
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return;
      const dir = chatSwitchDirection(e);
      if (!dir) return;
      const { ids, activeId, composer, onSwitch, onEdge, enabled } = latest.current;
      if (!enabled || !chatSwitchAllowed(e.target, composer?.current ?? null)) return;
      // Taken at both ends too, so the composer does not jump a paragraph
      // one press and switch chats the next.
      e.preventDefault();
      const order = ids();
      const target = chatSwitchTarget(order, activeId, dir);
      if (target) onSwitch(target);
      else if (activeId === null || order.includes(activeId)) onEdge(dir);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);
}
