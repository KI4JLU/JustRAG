import { useRef, useState } from 'react';
import { Button, SidePanel } from '@ki4jlu/design-system';
import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fireEvent, userEvent, waitFor, within } from 'storybook/test';
import { ChatTurnContext } from '../../chatTurns/context';
import { ChatTurnStore } from '../../chatTurns/store';
import { ChatHistoryProvider, useChatHistory } from '../../contexts/ChatHistoryContext';
import { FOLDED_SECTIONS_KEY } from '../../hooks/useFoldedSections';
import { useTheme } from '../../contexts/ThemeContext';
import type { ChatListEntry } from '../../types';
import { HistoryPanel } from './HistoryPanel';

const chats: ChatListEntry[] = Array.from({ length: 100 }, (_, i) => ({
  id: String(i), kbId: 'topic', kbName: 'Topic', kbRole: 'owner', kbVisibility: 'private', userId: 'user',
  title: `Chat ${i + 1}`, createdAt: '2026-10-01', updatedAt: '2026-10-01',
}));

function PagingPanel({ sparse = false, live = false }: { sparse?: boolean; live?: boolean }) {
  const history = useChatHistory();
  const { t } = useTheme();
  const [open, setOpen] = useState(true);
  const [count, setCount] = useState(live ? chats.length : 20);
  const [turns] = useState(() => new ChatTurnStore());
  const revision = useRef(0);
  // Old research chats count towards the server page, but have no chat row.
  const rows = chats.slice(sparse ? 18 : 0, count);
  const maximum = live ? chats.length : 60;
  return (
    <ChatTurnContext.Provider value={live ? turns : null}>
    <ChatHistoryProvider value={{ ...history, chats: rows, hasMore: count < maximum,
      loadMore: () => setCount(n => Math.min(n + 20, maximum)) }}>
      {live && <Button onClick={() => {
        const next = ++revision.current;
        turns.receive({ chatId: '0', kbId: 'topic', turn: { id: 'turn', status: 'finished', reason: null, revision: next }, unread: true });
      }}>Receive answer</Button>}
      <SidePanel side="left" width={320} style={{ height: 320 }} isOpen={open}
        onCollapse={() => setOpen(false)} onExpand={() => setOpen(true)}
        collapseLabel="Collapse panel" expandLabel="Expand panel"
        collapsedPreview={<HistoryPanel />} aria-label={t('history')}>
        <HistoryPanel />
      </SidePanel>
    </ChatHistoryProvider>
    </ChatTurnContext.Provider>
  );
}

const meta = {
  title: 'History/Paging', component: PagingPanel, parameters: { layout: 'fullscreen' },
  beforeEach: () => {
    const saved = localStorage.getItem(FOLDED_SECTIONS_KEY);
    localStorage.removeItem(FOLDED_SECTIONS_KEY);
    return () => {
      if (saved === null) localStorage.removeItem(FOLDED_SECTIONS_KEY);
      else localStorage.setItem(FOLDED_SECTIONS_KEY, saved);
    };
  },
} satisfies Meta<typeof PagingPanel>;
export default meta;
type Story = StoryObj<typeof meta>;

export const Underfilled: Story = {
  args: { sparse: true },
  play: async ({ canvas }) => {
    await canvas.findByText('Chat 40');
    await expect(canvas.queryByText('Chat 41')).toBeNull();
  },
};

export const FoldAndReopen: Story = {
  play: async ({ canvas }) => {
    const panel = canvas.getByRole('complementary');
    const fold = canvas.getByRole('button', { name: panel.getAttribute('aria-label')! });
    const row = canvas.getByText('Chat 1');
    await userEvent.click(fold);
    await expect(row).not.toBeVisible();
    // The bottom of the reopened list sits inside the scroll root's prefetch
    // margin. No scroll or click on the sentinel should be needed.
    panel.style.height = '1000px';
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    await expect(canvas.queryByText('Chat 21')).toBeNull();
    await userEvent.click(fold);
    await canvas.findByText('Chat 40');
  },
};

export const CollapsedRail: Story = {
  play: async ({ canvas }) => {
    await userEvent.click(canvas.getByRole('button', { name: 'Collapse panel' }));
    const last = canvas.getByRole('button', { name: 'Chat 20' });
    await expect(canvas.queryByRole('button', { name: 'Chat 21' })).toBeNull();
    last.scrollIntoView({ block: 'end' });
    await canvas.findByRole('button', { name: 'Chat 40' });
  },
};

export const RowEstimate: Story = {
  play: async ({ canvas }) => {
    const row = within(canvas.getByRole('complementary')).getByText('Chat 1').closest('li')!;
    await waitFor(() => expect(row.getBoundingClientRect().height).toBeGreaterThan(0));
    // A fresh skipped card has no remembered size. Its placeholder should
    // occupy exactly as much block space as the visible design-system card.
    const skipped = row.cloneNode(true) as HTMLElement;
    skipped.style.contentVisibility = 'hidden';
    row.after(skipped);
    try {
      await expect(skipped.getBoundingClientRect().height).toBe(row.getBoundingClientRect().height);
    } finally { skipped.remove(); }
  },
};


export const LiveMarker: Story = {
  args: { live: true },
  play: async ({ canvas }) => {
    await canvas.findByText('Chat 100');
    const trigger = canvas.getByRole('button', { name: 'Receive answer' });
    const target = canvas.getByText('Chat 1').closest('li')!;
    const times = [];
    for (let i = 0; i < 6; i++) {
      const start = performance.now();
      await fireEvent.click(trigger);
      await new Promise(resolve => requestAnimationFrame(() => resolve(undefined)));
      times.push(Math.round((performance.now() - start) * 10) / 10);
    }
    await expect(target.querySelector('[data-slot=sidebar-card-icon][data-status]')).not.toBeNull();
    await expect(canvas.getAllByTestId('history-item-title')).toHaveLength(100);
    console.warn(`History marker commit and next frame, 100 chats: ${times.join(', ')} ms`);
  },
};
