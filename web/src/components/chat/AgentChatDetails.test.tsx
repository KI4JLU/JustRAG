import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { KnowledgeBase, Message, MessageAttachment, TrajectoryEvent } from '../../types';
import { FilePanelContext } from '../../contexts/FilePanelContext';
import { AgentChatDetails } from './AgentChatDetails';
import { chatSearchedTopic, chatSkills, chatSubagents } from './chatCapabilities';

vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (key: string) => key, language: 'de' }) }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ error: vi.fn() }) }));

const hash = '0123456789abcdef0123';
const call = (id: string, reason: string, query?: string): TrajectoryEvent => ({ stage: 'decision', decision: 'agent_tool_call', reason, tool_call_id: id, query } as TrajectoryEvent);
const result = (id: string, failed = false): TrajectoryEvent => ({ stage: 'decision', decision: failed ? 'agent_tool_call_failed' : 'agent_tool_call_result', tool_call_id: id } as TrajectoryEvent);
const answer = (trajectory: TrajectoryEvent[], attachments?: MessageAttachment[]) => ({ role: 'ai', content: 'Antwort', trajectory, attachments }) as unknown as Message;
const question = { role: 'user', content: 'Frage' } as unknown as Message;
const ask = (content: string) => ({ role: 'user', content }) as unknown as Message;
const skill = (name: string): TrajectoryEvent => ({ stage: 'agent_skill_load', query: name } as TrajectoryEvent);
const file = (name: string, mime = 'text/markdown') => ({ userFileId: `id-${name}`, name, mime, size: 10 }) as unknown as MessageAttachment;

describe('chatSkills', () => {
  it('lists the loaded skills once per answer, in the order first loaded; a command alone loads none', () => {
    expect(chatSkills([
      ask('/writing-skills was macht der Skill?'), answer([skill('writing-skills'), skill('pdf'), skill('pdf')]),
      ask('/nonexistent erkläre das'), answer([]),
      question, answer([skill('pdf')]),
    ])).toEqual([{ name: 'writing-skills', count: 1 }, { name: 'pdf', count: 2 }]);
  });
});

describe('chatSearchedTopic', () => {
  it('is true once the agent or a subagent searched the topic', () => {
    expect(chatSearchedTopic([question, answer([call('a', 'Agent')])])).toBe(false);
    expect(chatSearchedTopic([question, answer([{ ...call('k', 'kb_search', 'Fristen'), parent_call_id: 'a' }])])).toBe(true);
  });
});

describe('chatSubagents', () => {
  const messages = [
    question,
    answer([call('a', 'Agent', 'Security architecture'), call('b', `delegate_fristen_${hash}`), result('a'), result('b', true), call('c', 'Agent')]),
    question,
    // A subagent's own step carries its call as parent: it is no run of its own.
    answer([call('d', 'Agent', 'Privacy provider'), { ...call('x', 'Agent', 'nested'), parent_call_id: 'd' }]),
  ];

  it('lists one run per call with its outcome, by description or plugin name', () => {
    expect(chatSubagents(messages, 'settled')).toEqual([
      { id: 'a', tool: 'Agent', name: 'Security architecture', state: 'done' },
      { id: 'b', tool: `delegate_fristen_${hash}`, name: 'fristen', state: 'failed' },
      { id: 'c', tool: 'Agent', name: '', state: 'stopped' },
      { id: 'd', tool: 'Agent', name: 'Privacy provider', state: 'stopped' },
    ]);
  });

  it('marks an open call of the answer being written as running or waiting, older ones as stopped', () => {
    expect(chatSubagents(messages, 'answering').map(run => run.state)).toEqual(['done', 'failed', 'stopped', 'running']);
    expect(chatSubagents(messages, 'waiting').at(-1)?.state).toBe('waiting');
    // A newer question after it: that answer is over, whatever the turn does.
    expect(chatSubagents([...messages, question], 'answering').at(-1)?.state).toBe('stopped');
  });
});

describe('AgentChatDetails', () => {
  const row = (title: string) => screen.getByText(title).closest('li')!;

  it('leaves out empty sections, and says so when every section is empty', () => {
    const { rerender } = render(<AgentChatDetails status="idle" messages={[]} />);
    expect(screen.queryByText('detailsStatus')).toBeNull();
    expect(screen.queryByText('detailsResources')).toBeNull();
    expect(screen.getByText('detailsEmptyTitle')).toBeInTheDocument();
    expect(screen.getByText('detailsEmpty')).toBeInTheDocument();
    rerender(<AgentChatDetails status="idle" messages={[answer([skill('pdf')], [file('A.md')])]} />);
    expect(screen.queryByText('detailsEmpty')).toBeNull();
    expect(screen.queryByText('detailsResources')).toBeNull();
    expect(screen.queryByText('detailsSubagents')).toBeNull();
    const order = ['detailsResults', 'detailsSkills'].map(label => screen.getByText(label));
    expect(order[0].compareDocumentPosition(order[1]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('shows the sections in a fixed order, resources first', () => {
    const kb = { id: 'kb', name: 'Ordnungen', visibility: 'private', myRole: 'view' } as unknown as KnowledgeBase;
    render(<AgentChatDetails status="idle" topics={[{ kbId: 'kb', kb, addedBy: 'user' }]} messages={[answer([call('k', 'kb_search'), skill('pdf'), call('a', 'Agent', 'Plan'), result('a')], [file('A.md')])]} />);
    const order = ['detailsResources', 'detailsResults', 'detailsSubagents', 'detailsSkills'].map(label => screen.getByText(label));
    for (let i = 1; i < order.length; i++) expect(order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('lists the generated files, the subagents with their state, the topic and the skills', () => {
    const kb = { id: 'kb', name: 'Prüfungsordnungen', visibility: 'private', memberCount: 4, fileCount: 12, myRole: 'view' } as unknown as KnowledgeBase;
    const messages = [ask('/writing-skills los'), answer([call('k', 'kb_search'), skill('writing-skills'), call('a', 'Agent', 'Security architecture'), result('a'), call('b', 'Agent', 'Plan')], [file('Handoff.md')])];
    render(<AgentChatDetails status="answering" messages={messages} topics={[{ kbId: 'kb', kb, addedBy: 'agent' }, { kbId: 'old', kb: { ...kb, id: 'old', name: 'Alt' }, addedBy: 'user', stopped: true }]} />);
    expect(screen.queryByText('Alt')).toBeNull();
    expect(row('Handoff.md').querySelector('svg.lucide-file-type')).not.toBeNull();
    expect(within(row('Security architecture')).getByRole('img', { name: 'detailsSubagentDone' })).toBeInTheDocument();
    expect(within(row('Plan')).getByText('detailsSubagentRunning')).toHaveClass('sr-only');
    // The topic alone: no scope, document count or access rows.
    expect(row('Prüfungsordnungen')).toBeInTheDocument();
    expect(screen.queryByText('detailsScope')).toBeNull();
    expect(within(row('Prüfungsordnungen')).getByRole('img', { name: 'kbRoleView' })).toBeInTheDocument();
    expect(row('writing-skills')).toBeInTheDocument();
  });

  it('opens a result beside the chat and makes room', () => {
    const open = vi.fn();
    const opened = vi.fn();
    const report = file('Bericht.md');
    render(<FilePanelContext.Provider value={{ openFile: null, open }}>
      <AgentChatDetails status="ready" messages={[answer([], [report])]} onFileOpened={opened} />
    </FilePanelContext.Provider>);
    fireEvent.click(screen.getByRole('button', { name: 'Bericht.md' }));
    expect(open).toHaveBeenCalledWith(report);
    expect(opened).toHaveBeenCalled();
  });
});
