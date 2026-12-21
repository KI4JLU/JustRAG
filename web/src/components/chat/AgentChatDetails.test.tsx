import { render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { KnowledgeBase, Message } from '../../types';
import { AgentChatDetails } from './AgentChatDetails';
import { chatCapabilities } from './chatCapabilities';

vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (key: string) => key, language: 'de' }) }));

const hash = '0123456789abcdef0123';
const messages = [
  { role: 'user', content: 'Frage', createdAt: '2026-12-02T04:20:00Z' },
  { role: 'ai', content: 'Antwort', createdAt: '2026-12-02T04:21:00Z' },
] as unknown as Message[];
const toolUse = [{ name: 'kb_search', count: 2 }, { name: 'code_exec', count: 1 }, { name: `delegate_fristen_${hash}`, count: 1 }, { name: `mcp_wiki_${hash}`, count: 1 }];

describe('chatCapabilities', () => {
  it('splits the tool responses into tools and subagents by name', () => {
    expect(chatCapabilities(toolUse)).toEqual({
      tools: [{ name: 'kb_search', count: 2 }, { name: 'code_exec', count: 1 }, { name: 'wiki', count: 1 }],
      subagents: [{ name: 'fristen', count: 1, running: false }],
    });
  });

  it('marks the subagent of the answer being written as running', () => {
    expect(chatCapabilities(toolUse, { kind: 'subagent', name: 'plan' }).subagents[1]).toEqual({ name: 'plan', count: 0, running: true });
    expect(chatCapabilities(toolUse, { kind: 'subagent', name: 'fristen' }).subagents).toEqual([{ name: 'fristen', count: 1, running: true }]);
  });
});

describe('AgentChatDetails', () => {
  const row = (title: string) => screen.getByText(title).closest('li')!;

  it('shows an unstarted chat without resources, subagents or tools', () => {
    render(<AgentChatDetails agentName="Atlas Agent" status="idle" messages={[]} />);
    expect(within(row('detailsAgent')).getByText('Atlas Agent')).toBeInTheDocument();
    expect(within(row('detailsMessages')).getByText('0')).toBeInTheDocument();
    expect(within(row('detailsStarted')).getByText('–')).toBeInTheDocument();
    expect(screen.getByText('detailsStatusIdle')).toBeInTheDocument();
    expect(screen.getByText('detailsNoResources')).toBeInTheDocument();
    expect(screen.queryByText('detailsSubagents')).toBeNull();
    expect(screen.queryByText('detailsTools')).toBeNull();
  });

  it('lists the bound topic, the subagents and the tools with their counts', () => {
    const kb = { id: 'kb', name: 'Prüfungsordnungen', visibility: 'private', memberCount: 4, fileCount: 12, myRole: 'view' } as unknown as KnowledgeBase;
    render(<AgentChatDetails agentName="Atlas Agent" status="answering" messages={messages} startedAt="2026-12-02T04:20:00Z" kb={kb} toolUse={toolUse} />);
    expect(screen.getByText('detailsStatusAnswering')).toBeInTheDocument();
    expect(screen.getByText('Prüfungsordnungen')).toBeInTheDocument();
    expect(within(row('detailsScope')).getByText('detailsScopeShared')).toBeInTheDocument();
    expect(within(row('detailsDocuments')).getByText('12')).toBeInTheDocument();
    expect(within(row('detailsAccess')).getByText('detailsAccessRead')).toBeInTheDocument();
    expect(screen.getByText('fristen')).toBeInTheDocument();
    expect(within(row('stepToolKbSearch')).getByText('×2')).toBeInTheDocument();
    expect(within(row('wiki')).getByText('×1')).toBeInTheDocument();
  });
});
