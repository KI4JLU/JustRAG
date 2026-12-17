import { memo, useEffect, useMemo, useState } from 'react';
import { ShieldCheck } from 'lucide-react';
import { Alert, Badge, Button, FilterChips, SidebarPanel, Skeleton, Stack } from '@ki4jlu/design-system';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import { useTheme } from '../../contexts/ThemeContext';
import { userErrorMessage } from '../../utils/userErrors';

interface ProtocolEvent {
  id: string;
  type: string;
  actor: string;
  timestamp: string;
  details: Record<string, unknown>;
}

interface ProtocolPage {
  chat_id: string;
  steps: Record<string, number>;
  events: ProtocolEvent[];
  next_cursor: string | null;
}

const detailLabels: Record<string, string> = {
  path: 'pluginScriptPath', plugin_id: 'pluginId', connector: 'pluginConnector', agent: 'pluginSubagent', skill: 'pluginSkill', resource: 'pluginResource',
  model: 'agentLogModel', prompt_tokens: 'agentLogInput', cached_tokens: 'agentLogCached', completion_tokens: 'agentLogOutput',
  approved: 'agentLogApproved', scope: 'agentLogScope', automatic: 'agentLogAutomatic', tool: 'agentLogTool',
  status: 'agentLogStatus', size_bytes: 'agentLogBytes', truncated: 'agentLogTruncated', preview: 'agentLogPreview',
  arguments: 'agentLogArgs', call_id: 'agentLogCall', interrupt_id: 'agentLogInterrupt', reason: 'agentLogReason',
  requires_action: 'agentLogWaiting', redacted: 'agentLogRedacted',
  questions: 'agentLogQuestions', answers: 'agentLogAnswers', answered: 'agentLogAnswered',
};

const eventLabels: Record<string, string> = {
  'agent.connector_warning': 'pluginConnectorWarning',
  'agent.subagent_start': 'pluginSubagentStart', 'agent.subagent_end': 'pluginSubagentEnd', 'agent.subagent_step': 'agentLogSubagentStep', 'agent.skill_load': 'pluginSkillLoad',
  'agent.retry': 'agentLogRetried', 'agent.question': 'agentLogQuestion', 'user.question_answer': 'agentLogQuestionAnswer',
};

function actorLabel(actor: string, t: (key: string) => string) {
  return actor.includes('/') ? t('pluginSubagent') + ' · ' + actor.slice(actor.indexOf('/') + 1) : actor;
}

// Sub-agents of one kind can work at the same time: their call id tells their events apart.
function otherCall(group: ProtocolEvent[], event: ProtocolEvent) {
  // A skill load names no call, so the group's call is the one any of its events names.
  const call = group.find(e => e.details?.call_id)?.details.call_id;
  return !!call && !!event.details?.call_id && call !== event.details.call_id;
}

// Keep chronological order, including interleaved calls and pages that cut through a run.
function groupEvents(events: ProtocolEvent[]) {
  const groups: ProtocolEvent[][] = [];
  for (const event of events) {
    const previous = groups.at(-1);
    if (event.actor.includes('/') && previous?.[0].actor === event.actor && event.type !== 'agent.subagent_start' && !otherCall(previous, event)
      && previous.at(-1)?.type !== 'agent.subagent_end') previous.push(event);
    else groups.push([event]);
  }
  return groups;
}

/** A question's options and an answer as text lines instead of JSON. */
function questionDetails(details: Record<string, unknown>, t: (key: string) => string) {
  const { questions, answers } = details;
  return {
    ...details, tool: t('verbAskUser'),
    ...(Array.isArray(questions) && { questions: (questions as { question?: string; options?: string[] }[])
      .map(q => `${q.question ?? ''} (${(q.options ?? []).join(' / ')})`).join('\n') }),
    ...(!!answers && typeof answers === 'object' && { answers: Object.entries(answers).map(([q, a]) => `${q} ${a}`).join('\n') }),
  };
}

function protocolDetails(event: ProtocolEvent, t: (key: string) => string) {
  const details = event.details ?? {};
  if (event.type === 'agent.question' || event.type === 'user.question_answer') return questionDetails(details, t);
  if (details.tool !== 'run_skill_script') return details;
  const script = { ...details, tool: t('pluginScriptTool') };
  if (typeof details.arguments === 'string') {
    try {
      const args = JSON.parse(details.arguments);
      return { ...script, ...(typeof args?.skill === 'string' && { skill: args.skill }),
        ...(typeof args?.path === 'string' && { path: args.path }) };
    } catch { /* The protocol may truncate the arguments preview. Its separate path remains readable. */ }
  }
  return script;
}

/** The dot before an event says what kind it is: the reader's, the model's, a call, a pause, the end. */
function dotClass(event: ProtocolEvent) {
  if (isError(event)) return 'bg-error';
  if (event.type.startsWith('user.')) return 'bg-info';
  if (event.type === 'agent.confirmation_requested' || event.type === 'agent.question' || event.type === 'agent.tool_use') return 'bg-warning';
  if (event.type === 'session.turn_end') return 'bg-success';
  if (event.type.startsWith('agent.')) return 'bg-primary';
  return 'bg-outline';
}

function isError(event: ProtocolEvent) {
  const status = event.details?.status;
  return event.type === 'agent.connector_warning' || status === 'error' || status === 'failed';
}
const isSubagent = (event: ProtocolEvent) => event.actor.includes('/');

const EventRow = memo(function EventRow({ event, clock }: { event: ProtocolEvent; clock: Intl.DateTimeFormat }) {
  const { t } = useTheme();
  const user = event.type.startsWith('user.');
  return <li className="flex items-start gap-2.5 py-1.5 break-words [content-visibility:auto] [contain-intrinsic-size:auto_3rem]">
    <time dateTime={event.timestamp} className="w-14 shrink-0 pt-0.5 font-mono text-xs text-on-surface-variant">{clock.format(new Date(event.timestamp))}</time>
    <span aria-hidden="true" className={'mt-1.5 size-2 shrink-0 rounded-full ' + dotClass(event)} />
    <div className="flex min-w-0 flex-1 flex-col gap-0.5">
      <Stack direction="row" gap="sm" wrap align="center">
        <strong className="font-mono text-xs font-medium">{eventLabels[event.type] ? t(eventLabels[event.type]) : event.type}</strong>
        <Badge tone={user ? 'info' : isSubagent(event) ? 'neutral' : 'secondary'}>{user ? t('agentLogUser') : actorLabel(event.actor, t)}</Badge>
      </Stack>
      <dl className="m-0 text-xs leading-snug text-on-surface-variant">{Object.entries(protocolDetails(event, t)).filter(([key, value]) => key !== 'resource' || value !== '').map(([key, value]) => <div key={key}>
        <dt className="inline">{detailLabels[key] ? t(detailLabels[key]) : key}</dt>{' · '}
        <dd className="m-0 inline whitespace-pre-wrap text-on-surface">{typeof value === 'boolean' ? t(value ? 'agentYes' : 'agentNo')
          : typeof value === 'object' ? JSON.stringify(value) : String(value)}</dd>
      </div>)}</dl>
    </div>
  </li>;
});

const CHUNK = 25;

export function AgentProtocolPanel({ chatId }: { chatId: string }) {
  const { t, language } = useTheme();
  const [page, setPage] = useState<ProtocolPage>();
  const [error, setError] = useState<unknown>();
  const [loading, setLoading] = useState(true);
  const [filter, setFilter] = useState('');
  const [shown, setShown] = useState(CHUNK);
  const [request, setRequest] = useState<{ cursor?: string | null }>({});
  useEffect(() => {
    const controller = new AbortController();
    const query = new URLSearchParams({ limit: '50' });
    if (request.cursor) query.set('cursor', request.cursor);
    void axios.get<ProtocolPage>(`${API_BASE_URL}/api/chats/${encodeURIComponent(chatId)}/agent-events?${query}`,
      { signal: controller.signal }).then(({ data }) => {
      if (controller.signal.aborted) return;
      if (data.chat_id !== chatId) throw new Error('unexpected chat');
      setPage(prev => request.cursor && prev ? { ...data, events: [...prev.events, ...data.events] } : data);
    }).catch(failure => {
      if (!controller.signal.aborted) setError(failure);
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [chatId, request]);
  const options = useMemo(() => [{ value: '', label: t('agentLogAll') },
    ...Array.from(new Set(page?.events.map(event => event.type)), type => ({ value: type, label: eventLabels[type] ? t(eventLabels[type]) : type }))], [page, t]);
  const rows = useMemo(() => filter ? page?.events.filter(event => event.type === filter) : page?.events, [page, filter]);
  const count = rows?.length ?? 0;
  useEffect(() => {
    if (shown >= count) return;
    const timer = setTimeout(() => setShown(n => n + CHUNK), 0);
    return () => clearTimeout(timer);
  }, [shown, count]);
  const groups = useMemo(() => {
    const visible = rows?.slice(0, shown) ?? [];
    // Filtering may hide the start/end boundaries between calls to the same subagent.
    return filter ? visible.map(event => [event]) : groupEvents(visible);
  }, [rows, shown, filter]);
  const clock = useMemo(() => new Intl.DateTimeFormat(language, { timeStyle: 'medium' }), [language]);

  return <SidebarPanel title={t('agentProtocol')} titleAside={<Badge>Admin</Badge>}>
    <Stack gap="md" className="px-2.5 pt-2 text-sm">
      {page && <>
        <small>{t('agentLogChat')} · {page.chat_id}</small>
        <Stack direction="row" gap="sm" wrap>{Object.entries(page.steps).map(([agent, steps]) =>
          <Badge key={agent} title={agent}>{actorLabel(agent, t)} · {t('agentStepsCount').replace('{n}', String(steps))}</Badge>)}</Stack>
        <FilterChips aria-label={t('agentLogFilter')} options={options} value={filter}
          onValueChange={value => { setFilter(value); setShown(CHUNK); }} />
        {count ? <ol aria-label={t('agentLogEvents')} className="m-0 flex list-none flex-col p-0">
          {groups.map(group => group.length === 1 ? <EventRow key={group[0].id} event={group[0]} clock={clock} />
            : <li key={group[0].id}>
              <ol aria-label={group[0].actor} className="m-0 ml-16 flex list-none flex-col border-l-2 border-outline p-0 pl-3">
                {group.map(event => <EventRow key={event.id} event={event} clock={clock} />)}
              </ol>
            </li>)}
        </ol> : <p className="m-0 text-on-surface-variant">{t('agentLogEmpty')}</p>}
      </>}
      {loading && <Skeleton aria-label={t('loading')} className="h-20" />}
      {!!error && <Alert tone="warning">{userErrorMessage(error, t, { fallbackKey: 'agentLogFailed' })}</Alert>}
      {!loading && (error || page?.next_cursor) ? <Button variant="outline" onClick={() => {
        setLoading(true);
        setError(undefined);
        setRequest({ cursor: page?.next_cursor });
      }}>
        {t(error ? 'agentLogRetry' : 'agentLogMore')}</Button> : null}
      <Stack direction="row" gap="sm" align="center" className="border-t border-outline-variant pt-3 text-xs text-on-surface-variant">
        <ShieldCheck aria-hidden="true" className="size-3.5 shrink-0" />
        <span>{t('agentLogPrivacy')}</span>
      </Stack>
    </Stack>
  </SidebarPanel>;
}
