import { useEffect, useId, useRef, useState } from 'react';
import {
  Alert, AlertDescription, Badge, Button, InfoHint, Popover, PopoverAction, PopoverBody, PopoverContent, PopoverFooter, PopoverHeader, PopoverTitle, PopoverTrigger, ProgressRing, SegmentedMeter, SegmentedMeterLegend,
  Skeleton, Spinner, Stack, type SegmentedMeterShare,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { useAgentContext } from '../../hooks/useAgentContext';
import { userErrorMessage } from '../../utils/userErrors';

export function AgentContextIndicator({ context, running, canCompact }: { context: ReturnType<typeof useAgentContext>; running: boolean; canCompact: boolean }) {
  const { t, language } = useTheme();
  const reasonId = useId();
  const composer = useRef<HTMLFormElement | null>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const summarizing = useRef(false);
  if (context.loading) return <Skeleton aria-label={t('loading')} className="size-8 rounded-full" />;
  if (context.loadError) {
    const label = `${userErrorMessage(context.loadError, t, { fallbackKey: 'contextLoadError' })} ${t('historyRetry')}`;
    return <Button type="button" variant="ghost" size="sm" aria-label={label} title={label} onClick={context.refresh}>
      {t('contextRetry')}
    </Button>;
  }
  const data = context.snapshot;
  if (!data?.enabled || data.usedPercent <= 30) return null;
  const warning = data.usedPercent >= data.thresholdPercent;
  const used = String(data.usedPercent);
  const title = t('contextRing').replace('{n}', used);
  const actionError = context.actionError;
  const refusal = actionError?.code;
  const blocked = refusal === 'context_nothing_to_compact' || refusal === 'context_compaction_disabled' || refusal === 'not_available_in_preview';
  // With tool events, the message count alone cannot identify the retained four-event tail.
  const short = data.messageCount <= 4 && data.toolCallCount === 0;
  const reason = running || context.compacting ? t('contextBusy') : short ? t('contextNothing') : undefined;
  const error = !context.compacting && actionError && userErrorMessage(actionError, t, { fallbackKey: 'contextActionError' });
  const percent = new Intl.NumberFormat(language, { style: 'percent' });
  const freeLabel = t('contextFree');
  const formatPercent = (value: number) => percent.format(value / 100);
  const segments: SegmentedMeterShare[] = [
    { label: t('contextInstructions'), value: data.shares.instructions, tone: 'chart-1', description: t('contextInstructionsHint') },
    { label: t('contextHistory'), value: data.shares.history, tone: 'chart-2',
      description: t(data.messageCount === 1 ? 'contextMessage' : 'contextMessages').replace('{n}', String(data.messageCount)) },
    { label: t('contextTopics'), value: data.shares.kb, tone: 'chart-3' },
    { label: t('contextTools'), value: data.shares.tools, tone: 'chart-4',
      description: t(data.toolCallCount === 1 ? 'contextCall' : 'contextCalls').replace('{n}', String(data.toolCallCount)) },
  ];
  // The status note in the transcript takes over while Atlas summarises; a refusal reopens the popover.
  const compact = async () => {
    summarizing.current = true;
    setOpen(false);
    if (!await context.compact()) setOpen(true);
  };
  return <Popover open={open} onOpenChange={setOpen}>
    <PopoverTrigger asChild>
      <Button type="button" variant="ghost" size="icon" className="size-9" aria-label={title} title={title}
        ref={node => {
          trigger.current = node;
          if (node) composer.current = node.form;
        }}>
        <ProgressRing size="xs" value={data.usedPercent}
          tone={warning ? 'warning' : 'default'} format={formatPercent} aria-label={title} />
      </Button>
    </PopoverTrigger>
    <PopoverContent side="top" align="end" collisionPadding={16} padding="none" size="md" aria-label={t('contextTitle')}
      onOpenAutoFocus={event => {
        // Otherwise the info button takes the focus and opens its tooltip.
        event.preventDefault();
        (event.currentTarget as HTMLElement).focus();
      }}
      onCloseAutoFocus={event => {
        // The trigger can disappear below 31% once the summary is done. Return to the message field.
        if (composer.current?.isConnected && (summarizing.current || !trigger.current)) {
          summarizing.current = false;
          event.preventDefault();
          composer.current.querySelector('textarea')?.focus();
        }
      }}>
      <PopoverHeader>
        <PopoverTitle>{t('contextTitle')}</PopoverTitle>
        <InfoHint label={t('contextInfo')}>{t('contextExplanation')}</InfoHint>
        <PopoverAction><Badge appearance="text" tone={warning ? 'warning' : 'neutral'}>{t('contextUsed').replace('{n}', used)}</Badge></PopoverAction>
      </PopoverHeader>
      <PopoverBody>
        <Stack gap="sm" className="p-3">
          <SegmentedMeter segments={segments} freeLabel={freeLabel} format={formatPercent}
            threshold={{ value: data.thresholdPercent, label: t('contextThreshold').replace('{n}', String(data.thresholdPercent)) }}>
            <SegmentedMeterLegend format={formatPercent} />
          </SegmentedMeter>
          {canCompact && (error || reason) && <Alert id={reasonId} tone={error ? 'warning' : 'neutral'} live={error ? 'assertive' : 'off'}>
            <AlertDescription>{error || reason}</AlertDescription>
          </Alert>}
        </Stack>
      </PopoverBody>
      {canCompact && <PopoverFooter>
        <Button type="button" size="sm" disabled={!!reason || blocked}
          aria-describedby={error || reason ? reasonId : undefined} onClick={() => void compact()}>{t('contextCompact')}</Button>
      </PopoverFooter>}
    </PopoverContent>
  </Popover>;
}

export function AgentCompactionNote() {
  const { t } = useTheme();
  const note = useRef<HTMLDivElement>(null);
  // Braces: scrollIntoView returns a Promise in newer browsers, which React would call as the cleanup.
  useEffect(() => { void note.current?.scrollIntoView?.({ block: 'end', behavior: 'smooth' }); }, []);
  return <Alert ref={note} live="polite" icon={<Spinner aria-hidden="true" />}>
    <AlertDescription>{t('contextCompacting')}</AlertDescription>
  </Alert>;
}
