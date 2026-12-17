import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import axios from 'axios';
import { AgentProtocolPanel } from './AgentProtocolPanel';

vi.mock('axios');
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ language: 'en', t: (key: string) => key }) }));

it('pages with opaque cursors, renders all 150 events in order, and filters reserved event types', async () => {
  const events = Array.from({ length: 150 }, (_, n) => ({
    id: String(n), type: n % 2 ? 'agent.skill_load' : 'agent.tool_use', actor: 'atlas',
    timestamp: '2026-12-07T10:42:00Z', details: { preview: `event-${n}` },
  }));
  vi.mocked(axios.get).mockImplementation(async raw => {
    const params = new URL(raw, 'https://test.invalid').searchParams;
    expect(params.get('limit')).toBe('50');
    const page = [null, 'first +/= cursor', 'second'].indexOf(params.get('cursor'));
    expect(page).toBeGreaterThanOrEqual(0);
    return { data: { chat_id: 'chat', steps: { atlas: 25 }, events: events.slice(page * 50, (page + 1) * 50),
      next_cursor: ['first +/= cursor', 'second', null][page] } };
  });
  render(<AgentProtocolPanel chatId="chat" />);
  fireEvent.click(await screen.findByRole('button', { name: 'agentLogMore' }));
  await screen.findByText('event-99');
  fireEvent.click(screen.getByRole('button', { name: 'agentLogMore' }));
  const list = screen.getByRole('list', { name: 'agentLogEvents' });
  await waitFor(() => expect(list.children).toHaveLength(150));
  expect([...list.children].map(row => row.querySelector('dd')?.textContent)).toEqual(events.map(e => e.details.preview));
  expect(screen.queryByRole('button', { name: 'agentLogMore' })).toBeNull();
  expect(within(list).queryByRole('button')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'agent.skill_load' }));
  await waitFor(() => expect(list.children).toHaveLength(75));
  expect(within(list).queryByText('event-0')).toBeNull();
  expect(within(list).getByText('event-149')).toBeVisible();
  expect(axios.get).toHaveBeenCalledTimes(3);
});
