import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import axios from 'axios';
import { AgentProtocolPanel } from './AgentProtocolPanel';

vi.mock('axios');
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ language: 'en', t: (key: string) => key === 'agentStepsCount' ? 'Steps: {n}' : key }) }));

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
  fireEvent.click(screen.getByRole('button', { name: 'pluginSkillLoad' }));
  await waitFor(() => expect(list.children).toHaveLength(75));
  expect(within(list).queryByText('event-0')).toBeNull();
  expect(within(list).getByText('event-149')).toBeVisible();
  expect(axios.get).toHaveBeenCalledTimes(3);
});

it('groups a subagent run with its skill, end status and plugin-scoped step count', async () => {
  const actor = 'plugin-id/rechner';
  const base = { actor, timestamp: '2026-12-07T10:42:00Z' };
  vi.mocked(axios.get).mockResolvedValue({ data: { chat_id: 'chat', steps: { atlas: 1, [actor]: 3 }, events: [
    { ...base, id: 'a', type: 'agent.subagent_start', details: { agent: 'rechner' } },
    { ...base, id: 'b', type: 'agent.skill_load', details: { skill: 'werktage', resource: 'beispiel.txt' } },
    { ...base, id: 'c', type: 'agent.subagent_end', details: { status: 'step_limit_reached' } },
    { ...base, id: 'd', actor: 'atlas', type: 'agent.skill_load', details: { skill: 'other' } },
    { ...base, id: 'e', actor: 'atlas', type: 'agent.connector_warning', details: { connector: 'wiki', reason: 'invalid_input_schema' } },
  ] } });
  render(<AgentProtocolPanel chatId="chat" />);
  const group = within(await screen.findByRole('list', { name: actor }));
  expect(group.getAllByRole('listitem')).toHaveLength(3);
  for (const text of ['pluginSubagentStart', 'werktage', 'beispiel.txt', 'pluginSubagentEnd', 'step_limit_reached']) {
    expect(group.getByText(text)).toBeVisible();
  }
  expect(group.queryByText('other')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'pluginConnectorWarning' }));
  const warnings = within(screen.getByRole('list', { name: 'agentLogEvents' }));
  expect(warnings.getAllByRole('listitem')).toHaveLength(1);
  for (const text of ['pluginConnectorWarning', 'pluginConnector', 'wiki', 'invalid_input_schema']) {
    expect(warnings.getByText(text)).toBeVisible();
  }
  expect(screen.getAllByTitle(actor).some(el => el.textContent?.includes('Steps: 3'))).toBe(true);
});

it('keeps sub-agents that work at the same time apart by their call', async () => {
  const actor = 'atlas/general-purpose';
  const base = { actor, timestamp: '2026-12-07T10:42:00Z' };
  vi.mocked(axios.get).mockResolvedValue({ data: { chat_id: 'chat', steps: {}, events: [
    { ...base, id: 'a', type: 'agent.skill_load', details: { skill: 'cut-off' } },
    { ...base, id: 'b', type: 'agent.subagent_step', details: { call_id: 'a1', tool: 'web_search' } },
    { ...base, id: 'c', type: 'agent.subagent_start', details: { call_id: 'a2' } },
    { ...base, id: 'd', type: 'agent.subagent_step', details: { call_id: 'a1', tool: 'web_fetch' } },
    { ...base, id: 'e', type: 'agent.subagent_step', details: { call_id: 'a2', tool: 'Read' } },
  ] } });
  render(<AgentProtocolPanel chatId="chat" />);
  const groups = await screen.findAllByRole('list', { name: actor });
  expect(groups).toHaveLength(1);
  expect(within(groups[0]).getByText('web_search')).toBeVisible();
  expect(within(groups[0]).queryByText('web_fetch')).toBeNull();
});

it('labels script runs and extracts the skill from complete arguments, keeping the path for truncated ones', async () => {
  const base = { actor: 'atlas', timestamp: '2026-12-07T10:42:00Z', type: 'agent.tool_use' };
  vi.mocked(axios.get).mockResolvedValue({ data: { chat_id: 'chat', steps: {}, events: [
    { ...base, id: 'a', details: { tool: 'run_skill_script', path: 'scripts/day.py', arguments: '{"skill":"workdays","path":"scripts/day.py"}' } },
    { ...base, id: 'b', details: { tool: 'run_skill_script', path: 'scripts/other.py', arguments: '{"args":["truncated' } },
  ] } });
  render(<AgentProtocolPanel chatId="chat" />);
  expect(await screen.findByText('workdays')).toBeVisible();
  expect(screen.getAllByText('pluginScriptTool')).toHaveLength(2);
  expect(screen.getByText('scripts/day.py')).toBeVisible();
  expect(screen.getByText('scripts/other.py')).toBeVisible();
});
