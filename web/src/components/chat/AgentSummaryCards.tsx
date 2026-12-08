import { useEffect, useRef } from 'react';
import { ListCollapse } from 'lucide-react';
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger, Badge, Card, Stack } from '@ki4jlu/design-system';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { useTheme } from '../../contexts/ThemeContext';
import type { ContextCompaction } from '../../hooks/useAgentContext';

// Markdown only: raw HTML in a summary stays text and no image is loaded.
const REMARK = [remarkGfm];
const DISALLOWED = ['img'];

/** Brings a summary the user just asked for into view: it sits above the messages Atlas kept. */
function Reveal() {
  const mark = useRef<HTMLSpanElement>(null);
  useEffect(() => mark.current?.scrollIntoView?.({ block: 'start', behavior: 'smooth' }), []);
  return <span ref={mark} aria-hidden="true" className="sr-only" />;
}

export function AgentSummaryCards({ cards, seeCitations, fresh }: { cards: ContextCompaction[]; seeCitations: boolean;
  /** The summary made in this session opens; one the user asked for also scrolls into view. */
  fresh?: { id: string; manual: boolean } }) {
  const { t, language } = useTheme();
  const time = new Intl.DateTimeFormat(language, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
  return cards.map(card => {
    const { messages, files, sources } = card.counts;
    const divider = t(messages === 1 ? 'contextDividerOne' : 'contextDivider').replace('{n}', String(messages));
    const isFresh = fresh?.id === card.id;
    return <Stack key={card.id} gap="md" className="transcript-row">
      {isFresh && fresh.manual && <Reveal />}
      <div role="status" className="flex items-center gap-3 text-[13px] text-on-surface-variant">
        <span aria-hidden="true" className="h-px flex-1 bg-outline-variant" />
        <span className="flex items-center gap-1.5"><ListCollapse aria-hidden="true" className="size-3.5" />
          {divider} · <time dateTime={card.at}>{time.format(new Date(card.at))}</time></span>
        <span aria-hidden="true" className="h-px flex-1 bg-outline-variant" />
      </div>
      <Card className="px-4 py-1">
        <Accordion type="single" collapsible defaultValue={isFresh ? card.id : undefined}>
          <AccordionItem value={card.id}>
            <AccordionTrigger aria-label={t('contextSummary')} aria-describedby={`context-summary-description-${card.id}`}>
              <span className="flex min-w-0 flex-1 flex-wrap items-baseline justify-between gap-x-3">
                <span className="text-sm font-semibold">{t('contextSummary')}</span>
                <small id={`context-summary-description-${card.id}`} className="text-xs font-normal text-on-surface-variant">{t('contextContinues')}</small>
              </span>
            </AccordionTrigger>
            <AccordionContent>
              <Stack gap="sm">
                {seeCitations && card.summary !== undefined ? <>
                  <div className="markdown-content break-words text-sm">
                    <ReactMarkdown remarkPlugins={REMARK} disallowedElements={DISALLOWED} unwrapDisallowed>{card.summary}</ReactMarkdown>
                  </div>
                  <Stack direction="row" gap="sm" wrap align="center" className="text-xs text-on-surface-variant">
                    <span>{t('contextKept')}</span>
                    <Badge>{t(files === 1 ? 'filesCountOne' : 'filesCount').replace('{n}', String(files))}</Badge>
                    <Badge>{t(sources === 1 ? 'contextSource' : 'contextSources').replace('{n}', String(sources))}</Badge>
                  </Stack>
                </> : <p>{t('contextRestricted')}</p>}
                <small className="text-xs text-on-surface-variant">{t('contextOriginals')}</small>
              </Stack>
            </AccordionContent>
          </AccordionItem>
        </Accordion>
      </Card>
    </Stack>;
  });
}
