import { useEffect, useId, useRef, useState } from 'react';
import { AccentSwatch, Alert, AlertDescription, Button, Item, ItemContent, ItemDescription, ItemGroup,
  ItemTitle, Popover, PopoverBody, PopoverContent, PopoverAction, PopoverFooter, PopoverHeader, PopoverTitle, PopoverTrigger,
  Separator, Skeleton, Spinner, Stack } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { AgentContextSnapshot, useAgentContext } from '../../hooks/useAgentContext';
import { userErrorMessage } from '../../utils/userErrors';

const categories = [
  ['instructions', 'contextInstructions', 'var(--color-chart-1)'],
  ['history', 'contextHistory', 'var(--color-chart-2)'],
  ['kb', 'contextTopics', 'var(--color-chart-3)'],
  ['tools', 'contextTools', 'var(--color-chart-4)'],
  ['free', 'contextFree', 'var(--color-chart-track)'],
] as const;

function shareBar({ shares, thresholdPercent }: AgentContextSnapshot) {
  let start = 0;
  const segments = categories.map(([key, , color]) => {
    const end = start + shares[key];
    const segment = `${color} ${start}% ${end}%`;
    start = end;
    return segment;
  });
  const mark = `${thresholdPercent}%`;
  return `linear-gradient(to right, transparent ${mark}, currentColor ${mark} calc(${mark} + 2px), transparent calc(${mark} + 2px)), linear-gradient(to right, ${segments.join(', ')})`;
}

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
  const ringCenter = 'linear-gradient(var(--color-surface), var(--color-surface)) padding-box';
  const usageArc = `conic-gradient(var(--color-${warning ? 'warning' : 'primary'}) ${used}%, var(--color-outline-variant) ${used}%) border-box`;
  const title = t('contextRing').replace('{n}', used);
  const actionError = context.actionError;
  const refusal = actionError?.code;
  const blocked = refusal === 'context_nothing_to_compact' || refusal === 'context_compaction_disabled' || refusal === 'not_available_in_preview';
  // With tool events, the message count alone cannot identify the retained four-event tail.
  const short = data.messageCount <= 4 && data.toolCallCount === 0;
  const reason = running || context.compacting ? t('contextBusy') : short ? t('contextNothing') : undefined;
  const error = !context.compacting && actionError && userErrorMessage(actionError, t, { fallbackKey: 'contextActionError' });
  const percent = new Intl.NumberFormat(language, { style: 'percent' });
  // The status note in the transcript takes over while Atlas summarises; a refusal reopens the popover.
  const compact = async () => {
    summarizing.current = true;
    setOpen(false);
    if (!await context.compact()) setOpen(true);
  };
  return <Popover open={open} onOpenChange={setOpen}>
    <PopoverTrigger asChild>
      <Button type="button" variant="ghost" size="icon" aria-label={title} title={title}
        ref={node => {
          trigger.current = node;
          if (node) composer.current = node.form;
        }}>
        <AccentSwatch accent="standard" className="size-5 border-2 border-transparent forced-colors:border-[ButtonText]" style={{
          background: [ringCenter, usageArc].join(', '),
        }} />
      </Button>
    </PopoverTrigger>
    <PopoverContent side="top" align="end" collisionPadding={16} padding="none" size="lg" aria-label={t('contextTitle')}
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
        <PopoverAction><span className={'text-[13px] ' + (warning ? 'text-warning' : 'text-on-surface-variant')}>{t('contextUsed').replace('{n}', used)}</span></PopoverAction>
      </PopoverHeader>
      <PopoverBody>
        <Stack gap="sm" className="p-3">
          <Separator role="meter" aria-label={t('contextTitle')} aria-valuenow={data.usedPercent} aria-valuemin={0} aria-valuemax={100}
            aria-valuetext={t('contextUsed').replace('{n}', used)} className="data-[orientation=horizontal]:h-2 rounded-full"
            style={{ background: shareBar(data) }} />
          <small>{t('contextThreshold').replace('{n}', String(data.thresholdPercent))}</small>
          <ItemGroup>
            {categories.map(([key, label, color]) => <Item key={key} size="sm">
              <AccentSwatch accent="standard" style={{ background: color }} />
              <ItemContent>
                <ItemTitle>{t(label)}</ItemTitle>
                {key === 'instructions' && <ItemDescription>{t('contextInstructionsHint')}</ItemDescription>}
                {key === 'history' && <ItemDescription>{t(data.messageCount === 1 ? 'contextMessage' : 'contextMessages').replace('{n}', String(data.messageCount))}</ItemDescription>}
                {key === 'tools' && <ItemDescription>{t(data.toolCallCount === 1 ? 'contextCall' : 'contextCalls').replace('{n}', String(data.toolCallCount))}</ItemDescription>}
              </ItemContent>
              <span>{percent.format(data.shares[key] / 100)}</span>
            </Item>)}
          </ItemGroup>
          <p className="m-0 rounded-xl bg-surface-container-low px-3 py-2.5 text-xs leading-normal text-on-surface-variant">{t('contextExplanation')}</p>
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
  useEffect(() => note.current?.scrollIntoView?.({ block: 'end', behavior: 'smooth' }), []);
  return <div ref={note} role="status" className="flex items-center gap-3 rounded-xl bg-surface-container-low px-3.5 py-2.5 text-[13.5px]">
    <Spinner aria-hidden="true" className="size-4 text-on-surface-variant" />
    <span className="flex-1">{t('contextCompacting')}</span>
  </div>;
}
