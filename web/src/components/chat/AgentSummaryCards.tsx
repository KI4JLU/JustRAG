import { useEffect, useId, useRef, useState } from 'react';
import { ArrowRight, Minimize2 } from 'lucide-react';
import { Badge, Button, Card, Stack } from '@ki4jlu/design-system';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { useTheme } from '../../contexts/ThemeContext';
import type { ContextCompaction } from '../../hooks/useAgentContext';

// Markdown only: raw HTML in a summary stays text and no image is loaded.
const REMARK = [remarkGfm];
const DISALLOWED = ['img'];

type Fresh = { id: string; manual: boolean };

/** One separator line per summary; its text opens the summary below it. */
function SummaryDivider({ card, seeCitations, fresh }: { card: ContextCompaction; seeCitations: boolean; fresh?: Fresh }) {
  const { t, language } = useTheme();
  const isFresh = fresh?.id === card.id;
  const [open, setOpen] = useState(isFresh);
  const panel = useId();
  const row = useRef<HTMLDivElement>(null);
  // A summary the user just asked for sits above the messages Atlas kept: bring it into view once.
  const reveal = isFresh && fresh.manual;
  useEffect(() => {
    if (reveal) row.current?.scrollIntoView?.({ block: 'start', behavior: 'smooth' });
  }, [reveal]);
  const { messages, files, sources, tokensBefore, tokensAfter } = card.counts;
  const time = new Intl.DateTimeFormat(language, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
  const compact = new Intl.NumberFormat(language, { notation: 'compact', maximumFractionDigits: 1 });
  const divider = t(messages === 1 ? 'contextDividerOne' : 'contextDivider').replace('{n}', String(messages));
  return <Stack ref={row} gap="sm" className="transcript-row">
    <div className="flex items-center gap-3">
      <span aria-hidden="true" className="h-px flex-1 bg-outline-variant" />
      <Button type="button" variant="ghost" size="sm" aria-expanded={open} aria-controls={panel} onClick={() => setOpen(v => !v)}>
        <Minimize2 aria-hidden="true" />
        <span>{divider}</span>
        {!!tokensBefore && !!tokensAfter && <span className="inline-flex items-center gap-1 tabular-nums"
          aria-label={t('contextTokensSaved').replace('{before}', compact.format(tokensBefore)).replace('{after}', compact.format(tokensAfter))}>
          {compact.format(tokensBefore)} <ArrowRight aria-hidden="true" className="size-3.5" /> {compact.format(tokensAfter)} {t('contextTokens')}
        </span>}
        <span>· <time dateTime={card.at}>{time.format(new Date(card.at))}</time></span>
      </Button>
      <span aria-hidden="true" className="h-px flex-1 bg-outline-variant" />
    </div>
    <div id={panel} hidden={!open}>
      {open && <Card className="px-4 py-3">
        <Stack gap="sm">
          <div className="flex flex-wrap items-baseline justify-between gap-x-3">
            <span className="text-sm font-semibold">{t('contextSummary')}</span>
            <small className="text-xs text-on-surface-variant">{t('contextContinues')}</small>
          </div>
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
      </Card>}
    </div>
  </Stack>;
}

export function AgentSummaryCards({ cards, seeCitations, fresh }: { cards: ContextCompaction[]; seeCitations: boolean;
  /** The summary made in this session opens; one the user asked for also scrolls into view. */
  fresh?: Fresh }) {
  return cards.map(card => <SummaryDivider key={card.id} card={card} seeCitations={seeCitations} fresh={fresh} />);
}
