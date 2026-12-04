import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createRef } from 'react';
import { ChatSwitchShortcut } from './ChatSwitchShortcut';
import { chatSwitchTarget } from './chatSwitchKeys';
import { HISTORY_FILTERS_KEY } from '../../hooks/useHistoryFilters';

const openChat = vi.fn<(chat: { id: string }) => void>();
let activeChatId: string | null = null;
let openTopicId: string | null = 'kb1';
let hasMore = false;
const loadMore = vi.fn();

// The sidebar's order: p1 is pinned (kept, above „Verlauf"); then „Verlauf"
// newest first: c3 (kb2), c2, c1. `$$` in c1's title must stay literal.
const CHATS = [
  { id: 'c1', kbId: 'kb1', kbName: 'Haushalt', title: 'Eins $$', createdAt: '2026-08-10T00:00:00Z', updatedAt: '2026-08-10T00:00:00Z' },
  { id: 'c3', kbId: 'kb2', kbName: 'Lehre', title: 'Drei', createdAt: '2026-08-12T00:00:00Z', updatedAt: '2026-08-12T00:00:00Z' },
  { id: 'c2', kbId: 'kb1', kbName: 'Haushalt', title: 'Zwei', createdAt: '2026-08-11T00:00:00Z', updatedAt: '2026-08-11T00:00:00Z' },
  { id: 'p1', kbId: 'kb1', kbName: 'Haushalt', title: 'Angeheftet', createdAt: '2026-08-01T00:00:00Z', updatedAt: '2026-08-01T00:00:00Z', pinnedAt: '2026-08-02T00:00:00Z' },
  { id: 'r1', kbId: 'kb1', kbName: 'Haushalt', title: 'Recherche', createdAt: '2026-08-19T00:00:00Z', updatedAt: '2026-08-19T00:00:00Z', type: 'research' },
];

const TEXTS: Record<string, string> = {
  chatSwitchedAnnouncement: 'Chat opened: {title}',
  chatSwitchFirst: 'No chat further up',
  chatSwitchLast: 'No chat further down',
};
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => TEXTS[k] ?? k, language: 'en' }) }));
vi.mock('../../contexts/ChatHistoryContext', () => ({
  useChatHistory: () => ({
    chats: CHATS, sections: [], activeChatId, openTopicId, sectionOf: () => 'my-topics', openChat, hasMore, loadMore,
  }),
}));

function memoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() { return data.size; },
    clear: () => data.clear(),
    getItem: (k: string) => data.get(k) ?? null,
    key: (i: number) => Array.from(data.keys())[i] ?? null,
    removeItem: (k: string) => { data.delete(k); },
    setItem: (k: string, v: string) => { data.set(k, v); },
  } as Storage;
}

// Elements a test puts on the page itself; removed again even when it fails.
const added: Element[] = [];
function add<T extends Element>(el: T): T {
  document.body.appendChild(el);
  added.push(el);
  return el;
}

let composer: HTMLTextAreaElement;
const composerRef = createRef<HTMLTextAreaElement>() as { current: HTMLTextAreaElement | null };
beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage());
  vi.clearAllMocks();
  activeChatId = null;
  openTopicId = 'kb1';
  hasMore = false;
  composer = add(document.createElement('textarea'));
  composerRef.current = composer;
});
afterEach(() => {
  added.splice(0).forEach(el => el.remove());
  composerRef.current = null;
  vi.unstubAllGlobals();
});

const press = (keys: string) => userEvent.keyboard(keys);
const opened = () => openChat.mock.calls.map(([c]) => c.id);
const shortcut = (props: { transcriptKey?: number; loadFailed?: boolean; busy?: boolean } = {}) => (
  <ChatSwitchShortcut
    composer={composerRef}
    busy={props.busy ?? false}
    transcriptKey={props.transcriptKey ?? 0}
    loadFailed={props.loadFailed ?? false}
  />
);

describe('chatSwitchTarget', () => {
  const ids = ['c3', 'c2', 'c1'];
  it('steps through the list and stops at both ends', () => {
    expect(chatSwitchTarget(ids, 'c2', 'up')).toBe('c3');
    expect(chatSwitchTarget(ids, 'c2', 'down')).toBe('c1');
    expect(chatSwitchTarget(ids, 'c3', 'up')).toBeNull();
    expect(chatSwitchTarget(ids, 'c1', 'down')).toBeNull();
  });
  it('treats a new chat as above the first, and an unlisted chat as having no neighbours', () => {
    expect(chatSwitchTarget(ids, null, 'down')).toBe('c3');
    expect(chatSwitchTarget(ids, null, 'up')).toBeNull();
    expect(chatSwitchTarget(ids, 'elsewhere', 'down')).toBeNull();
  });
});

describe('ChatSwitchShortcut', () => {
  it('walks the sidebar order — kept chats first, then the history across topics', async () => {
    activeChatId = 'p1';
    const { unmount } = render(shortcut());
    await press('{Alt>}{ArrowDown}{/Alt}');
    expect(opened()).toEqual(['c3']);
    unmount();
    activeChatId = 'c3';
    openChat.mockClear();
    render(shortcut());
    await press('{Alt>}{ArrowUp}{/Alt}');
    expect(opened()).toEqual(['p1']);
  });

  it('follows the filters the panel stored', async () => {
    window.localStorage.setItem(HISTORY_FILTERS_KEY, JSON.stringify({ topic: 'open' }));
    activeChatId = 'c2';
    render(shortcut());
    await press('{Alt>}{ArrowUp}{/Alt}');
    // c3 is in another topic: „only the open topic" leaves it out.
    expect(opened()).toEqual(['p1']);
  });

  it('takes the key in the composer, then focuses it and announces the chat once it is loaded', async () => {
    activeChatId = 'c2';
    const { rerender } = render(shortcut({ transcriptKey: 1 }));
    composer.focus();
    const down = new KeyboardEvent('keydown', { key: 'ArrowDown', altKey: true, bubbles: true, cancelable: true });
    act(() => { composer.dispatchEvent(down); });
    expect(down.defaultPrevented).toBe(true);
    expect(opened()).toEqual(['c1']);
    composer.blur();

    // Not yet: the chat's messages are not on screen.
    await new Promise(r => setTimeout(r, 80));
    expect(screen.getByRole('status')).toHaveTextContent('');

    activeChatId = 'c1';
    rerender(shortcut({ transcriptKey: 2 }));
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Chat opened: Eins $$'));
    expect(document.activeElement).toBe(composer);
  });

  it('keeps waiting when an earlier chat\'s transcript arrives first', async () => {
    activeChatId = 'c2';
    const { rerender } = render(shortcut({ transcriptKey: 1 }));
    await press('{Alt>}{ArrowDown}{/Alt}');
    // An earlier press's chat lands while the target's topic still loads.
    rerender(shortcut({ transcriptKey: 2 }));
    await new Promise(r => setTimeout(r, 80));
    expect(screen.getByRole('status')).toHaveTextContent('');
    activeChatId = 'c1';
    rerender(shortcut({ transcriptKey: 3 }));
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Chat opened: Eins $$'));
  });

  it('stops waiting when a click opens another chat first', async () => {
    activeChatId = 'c2';
    const { rerender } = render(shortcut({ transcriptKey: 1 }));
    await press('{Alt>}{ArrowDown}{/Alt}');
    // A click on c3 overtakes the press, and its transcript lands.
    activeChatId = 'c3';
    rerender(shortcut({ transcriptKey: 2 }));
    // Later the user opens c1 some other way: no stray announcement.
    activeChatId = 'c1';
    rerender(shortcut({ transcriptKey: 3 }));
    await new Promise(r => setTimeout(r, 80));
    expect(screen.getByRole('status')).toHaveTextContent('');
  });

  it('says nothing more when the load fails', async () => {
    activeChatId = 'c2';
    const { rerender } = render(shortcut({ transcriptKey: 1 }));
    await press('{Alt>}{ArrowDown}{/Alt}');
    activeChatId = 'c1';
    rerender(shortcut({ transcriptKey: 2, loadFailed: true }));
    await new Promise(r => setTimeout(r, 80));
    expect(screen.getByRole('status')).toHaveTextContent('');
    expect(document.activeElement).not.toBe(composer);
  });

  it('stops at the ends and says so', async () => {
    activeChatId = 'c1';
    render(shortcut());
    await press('{Alt>}{ArrowDown}{/Alt}');
    expect(opened()).toEqual([]);
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('No chat further down'));
  });

  it('at the end of the loaded page loads the next one and moves on once it is in', async () => {
    activeChatId = 'c1';
    hasMore = true;
    const { rerender } = render(shortcut());
    await press('{Alt>}{ArrowDown}{/Alt}');
    expect(loadMore).toHaveBeenCalledTimes(1);
    expect(opened()).toEqual([]);
    expect(screen.getByRole('status')).toBeEmptyDOMElement();
    // The page arrives: an older chat joins the list.
    CHATS.push({ id: 'c0', kbId: 'kb1', kbName: 'Haushalt', title: 'Null', createdAt: '2026-07-01T00:00:00Z', updatedAt: '2026-07-01T00:00:00Z' });
    try {
      rerender(shortcut());
      await waitFor(() => expect(opened()).toEqual(['c0']));
    } finally {
      CHATS.pop();
    }
  });

  it('says it is the end once the server has nothing more', async () => {
    activeChatId = 'c1';
    hasMore = true;
    const { rerender } = render(shortcut());
    await press('{Alt>}{ArrowDown}{/Alt}');
    hasMore = false;
    rerender(shortcut());
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('No chat further down'));
    expect(opened()).toEqual([]);
  });

  it('ignores key repeat, other modifiers and plain arrows', async () => {
    activeChatId = 'c2';
    render(shortcut());
    act(() => { window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', altKey: true, repeat: true })); });
    await press('{ArrowDown}');
    await press('{Alt>}{Shift>}{ArrowDown}{/Shift}{/Alt}');
    await press('{Control>}{Alt>}{ArrowDown}{/Alt}{/Control}');
    await press('{Meta>}{Alt>}{ArrowDown}{/Alt}{/Meta}');
    expect(opened()).toEqual([]);
  });

  it('leaves the key to other text fields, menus and open dialogs', async () => {
    activeChatId = 'c2';
    render(shortcut());
    add(document.createElement('input')).focus();
    await press('{Alt>}{ArrowDown}{/Alt}');
    const menu = document.createElement('div');
    menu.setAttribute('role', 'menu');
    const item = document.createElement('button');
    item.setAttribute('role', 'menuitem');
    menu.appendChild(item);
    add(menu);
    item.focus();
    await press('{Alt>}{ArrowDown}{/Alt}');
    composer.focus();
    add(document.createElement('div')).setAttribute('role', 'dialog');
    await press('{Alt>}{ArrowDown}{/Alt}');
    expect(opened()).toEqual([]);
  });

  it('lets the key through while an answer streams', () => {
    activeChatId = 'c2';
    render(shortcut({ busy: true }));
    const event = new KeyboardEvent('keydown', { key: 'ArrowDown', altKey: true, cancelable: true });
    act(() => { window.dispatchEvent(event); });
    expect(event.defaultPrevented).toBe(false);
    expect(opened()).toEqual([]);
  });

  it('opens the first chat with none open, also off a topic', async () => {
    openTopicId = null;
    render(shortcut());
    await press('{Alt>}{ArrowDown}{/Alt}');
    expect(opened()).toEqual(['p1']);
  });
});
