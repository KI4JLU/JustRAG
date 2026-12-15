import { useMemo, useState, type ReactNode } from 'react';
import { Activity, Bot, Clock, FileText, Library, Lock, MessageSquare, Search, Sparkles, Terminal, Users, Wrench } from 'lucide-react';
import { Badge, SidebarCard, SidebarCardList, SidebarPanel, SidebarSection, Stack } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { KnowledgeBase, Message } from '../../types';
import { toolNoun } from '../agentSteps/buildSteps';
import { WORK_STATE_KEY } from '../agentSteps/workState';
import { chatCapabilities, type ToolUse } from './chatCapabilities';

export type AgentChatStatus = 'idle' | 'ready' | 'answering' | 'waiting' | 'limit' | 'readOnly';

interface Props {
  agentName: string;
  status: AgentChatStatus;
  messages: readonly Message[];
  startedAt?: string;
  /** Tool responses of the whole thread, from the context snapshot. */
  toolUse?: readonly ToolUse[];
  /** The topic the chat is bound to; `null` while a bound topic cannot be read. */
  kb?: KnowledgeBase | null;
}

const STATUS_KEY: Record<AgentChatStatus, string> = {
  // A turn's state in the work log's words (WORK_STATE_KEY); the chat's own states are the sheet's.
  idle: 'detailsStatusIdle', ready: 'detailsStatusReady', answering: WORK_STATE_KEY.working,
  waiting: WORK_STATE_KEY.waiting, limit: 'detailsStatusLimit', readOnly: 'detailsStatusReadOnly',
};
const TOOL_ICON: Record<string, ReactNode> = {
  kb_search: <Search aria-hidden="true" />, keyword_search: <Search aria-hidden="true" />, web_search: <Search aria-hidden="true" />,
  code_exec: <Terminal aria-hidden="true" />,
};

/** The agent chat's details in the frame's card at the top right, as the topic chat's sources. */
export function AgentChatDetails({ agentName, status, messages, startedAt, toolUse, kb }: Props) {
  const { t, language } = useTheme();
  const [folded, setFolded] = useState<readonly string[]>([]);
  const active = messages.at(-1)?.pluginActivity;
  const { tools, subagents } = useMemo(() => chatCapabilities(toolUse, active), [toolUse, active]);
  const started = startedAt && new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(startedAt));
  const mine = messages.filter(message => message.role === 'user').length;
  const value = (text: ReactNode) => <Badge appearance="text">{text}</Badge>;
  const count = (text: ReactNode) => <Badge appearance="text" tone="primary">{text}</Badge>;
  const section = (id: string, label: string, aside: ReactNode, children: ReactNode) => (
    <SidebarSection label={label} aside={aside} open={!folded.includes(id)}
      onOpenChange={open => setFolded(prev => open ? prev.filter(key => key !== id) : [...prev, id])}>
      <SidebarCardList>{children}</SidebarCardList>
    </SidebarSection>
  );
  const running = subagents.filter(agent => agent.running).length;
  const scope = kb?.visibility === 'public' || kb?.isGlobal ? t('visibilityPublic') : (kb?.memberCount ?? 1) > 1 ? t('detailsScopeShared') : t('detailsScopePrivate');
  const access = kb?.myRole === 'owner' ? t('kbRoleOwner') : kb?.myRole === 'admin' ? t('kbRoleAdmin') : kb?.myRole === 'edit' ? t('kbRoleEdit') : t('detailsAccessRead');
  return (
    <SidebarPanel>
      <Stack asChild gap="none">
        <ul className="m-0 list-none p-0">
          {section('status', t('detailsStatus'), undefined, <>
            <SidebarCard icon={<Sparkles aria-hidden="true" />} title={t('detailsAgent')} extra={value(agentName)} />
            <SidebarCard icon={<Activity aria-hidden="true" />} title={t('detailsStatus')}
              extra={<Badge tone={status === 'answering' || status === 'waiting' ? 'warning' : 'neutral'}>{t(STATUS_KEY[status])}</Badge>} />
            <SidebarCard icon={<MessageSquare aria-hidden="true" />} title={t('detailsMessages')}
              extra={value(messages.length ? t('detailsMessageSplit').replace('{n}', String(messages.length)).replace('{mine}', String(mine)).replace('{agent}', String(messages.length - mine)) : '0')} />
            <SidebarCard icon={<Clock aria-hidden="true" />} title={t('detailsStarted')} extra={value(started || '–')} />
          </>)}
          {section('resources', t('detailsResources'), count(kb ? 1 : t('detailsNone')), kb ? <>
            <SidebarCard icon={<Library aria-hidden="true" />} title={kb.name} />
            <SidebarCard icon={<Users aria-hidden="true" />} title={t('detailsScope')} extra={value(scope)} />
            {kb.fileCount !== undefined && <SidebarCard icon={<FileText aria-hidden="true" />} title={t('detailsDocuments')} extra={value(kb.fileCount)} />}
            <SidebarCard icon={<Lock aria-hidden="true" />} title={t('detailsAccess')} extra={value(access)} />
          </> : <SidebarCard icon={<Library aria-hidden="true" />} title={t('detailsNoResources')} muted />)}
          {subagents.length > 0 && section('subagents', t('detailsSubagents'), count(running ? t('detailsRunning').replace('{n}', String(running)) : subagents.length),
            subagents.map(agent => <SidebarCard key={agent.name} icon={<Bot aria-hidden="true" />} title={agent.name}
              status={agent.running ? 'running' : undefined} extra={agent.count > 0 && !agent.running ? value(`×${agent.count}`) : undefined} />))}
          {tools.length > 0 && section('tools', t('detailsTools'), count(tools.length),
            tools.map(tool => <SidebarCard key={tool.name} icon={TOOL_ICON[tool.name] ?? <Wrench aria-hidden="true" />}
              title={toolNoun(t, tool.name)} extra={value(`×${tool.count}`)} />))}
        </ul>
      </Stack>
    </SidebarPanel>
  );
}
