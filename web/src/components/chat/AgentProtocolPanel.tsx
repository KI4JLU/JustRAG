import { memo, useEffect, useMemo, useState } from 'react';
import { Alert, Badge, Button, FilterChips, PanelSection, SidebarPanel, Skeleton, Stack } from '@ki4jlu/design-system';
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
};

const eventLabels: Record<string, string> = {
  'agent.connector_warning': 'pluginConnectorWarning',
  'agent.subagent_start': 'pluginSubagentStart', 'agent.subagent_end': 'pluginSubagentEnd', 'agent.skill_load': 'pluginSkillLoad',
};

function actorLabel(actor: string, t: (key: string) => string) {
  return actor.includes('/') ? t('pluginSubagent') + ' · ' + actor.slice(actor.indexOf('/') + 1) : actor;
}

// Keep chronological order, including interleaved calls and pages that cut through a run.
function groupEvents(events: ProtocolEvent[]) {
  const groups: ProtocolEvent[][] = [];
  for (const event of events) {
    const previous = groups.at(-1);
    if (event.actor.includes('/') && previous?.[0].actor === event.actor && event.type !== 'agent.subagent_start'
      && previous.at(-1)?.type !== 'agent.subagent_end') previous.push(event);
    else groups.push([event]);
  }
  return groups;
}

function protocolDetails(event: ProtocolEvent, t: (key: string) => string) {
  const details = event.details ?? {};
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

const EventRow = memo(function EventRow({ event, clock }: { event: ProtocolEvent; clock: Intl.DateTimeFormat }) {
  const { t } = useTheme();
  return <li className="break-words [content-visibility:auto] [contain-intrinsic-size:auto_5rem]">
    <Stack gap="sm">
      <Stack direction="row" gap="sm" wrap align="baseline">
        <time dateTime={event.timestamp}>{clock.format(new Date(event.timestamp))}</time>
        <strong title={event.type}>{eventLabels[event.type] ? t(eventLabels[event.type]) : event.type}</strong>
        <Badge title={event.actor}>{actorLabel(event.actor, t)}</Badge>
      </Stack>
      <dl className="m-0">{Object.entries(protocolDetails(event, t)).filter(([key, value]) => key !== 'resource' || value !== '').map(([key, value]) => <div key={key}>
        <dt className="inline">{detailLabels[key] ? t(detailLabels[key]) : key}</dt>{' · '}
        <dd className="inline whitespace-pre-wrap">{typeof value === 'boolean' ? t(value ? 'agentYes' : 'agentNo')
          : typeof value === 'object' ? JSON.stringify(value) : String(value)}</dd>
      </div>)}</dl>
    </Stack>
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
  const clock = useMemo(() => new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'medium' }), [language]);

  return <SidebarPanel title={t('agentProtocol')} titleAside={<Badge>Admin</Badge>}>
    <Stack gap="md" className="px-2.5 pt-2 text-sm">
      {page && <>
        <small>{t('agentLogChat')} · {page.chat_id}</small>
        <Stack direction="row" gap="sm" wrap>{Object.entries(page.steps).map(([agent, steps]) =>
          <Badge key={agent} title={agent}>{actorLabel(agent, t)} · {t('agentStepsCount').replace('{n}', String(steps))}</Badge>)}</Stack>
        <FilterChips aria-label={t('agentLogFilter')} options={options} value={filter}
          onValueChange={value => { setFilter(value); setShown(CHUNK); }} />
        {count ? <Stack asChild gap="md"><ol aria-label={t('agentLogEvents')} className="m-0 list-none p-0">
          {groups.map(group => group.length === 1 ? <EventRow key={group[0].id} event={group[0]} clock={clock} />
            : <li key={group[0].id}><PanelSection title={actorLabel(group[0].actor, t)}>
              <Stack asChild gap="sm"><ol aria-label={group[0].actor} className="m-0 list-none p-0">{group.map(event => <EventRow key={event.id} event={event} clock={clock} />)}</ol></Stack>
            </PanelSection></li>)}
        </ol></Stack> : <p>{t('agentLogEmpty')}</p>}
      </>}
      {loading && <Skeleton aria-label={t('loading')} className="h-20" />}
      {!!error && <Alert tone="warning">{userErrorMessage(error, t, { fallbackKey: 'agentLogFailed' })}</Alert>}
      {!loading && (error || page?.next_cursor) ? <Button variant="outline" onClick={() => {
        setLoading(true);
        setError(undefined);
        setRequest({ cursor: page?.next_cursor });
      }}>
        {t(error ? 'agentLogRetry' : 'agentLogMore')}</Button> : null}
    </Stack>
  </SidebarPanel>;
}
