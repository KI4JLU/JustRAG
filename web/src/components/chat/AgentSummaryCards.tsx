import { useEffect, useRef, useState } from 'react';
import { Minimize2 } from 'lucide-react';
import {
  Badge, Button, Card, CardContent, CardDescription, CardHeader, CardTitle, Collapsible, CollapsibleContent,
  CollapsibleTrigger, LabeledSeparator, Markdown, Stack,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import type { ContextCompaction } from '../../hooks/useAgentContext';

type Fresh = { id: string; manual: boolean };

/** One separator line per summary; its text opens the summary below it. */
function SummaryDivider({ card, seeCitations, fresh }: { card: ContextCompaction; seeCitations: boolean; fresh?: Fresh }) {
  const { t, language } = useTheme();
  const isFresh = fresh?.id === card.id;
  const [open, setOpen] = useState(isFresh);
  const row = useRef<HTMLDivElement>(null);
  // A summary the user just asked for sits above the messages Atlas kept: bring it into view once.
  const reveal = isFresh && fresh.manual;
  useEffect(() => {
    if (reveal) row.current?.scrollIntoView?.({ block: 'start', behavior: 'smooth' });
  }, [reveal]);
  const { messages, files, sources, tokensBefore, tokensAfter } = card.counts;
  const time = new Intl.DateTimeFormat(language, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
  const size = new Intl.NumberFormat(language, { notation: 'compact', maximumFractionDigits: 1 });
  const divider = t(messages === 1 ? 'contextDividerOne' : 'contextDivider').replace('{n}', String(messages));
  return <Collapsible asChild open={open} onOpenChange={setOpen}>
    <Stack ref={row} gap="sm" className="transcript-row">
      <LabeledSeparator>
        <CollapsibleTrigger asChild>
          <Button type="button" variant="ghost" size="sm">
            <Minimize2 aria-hidden="true" />
            <span>{divider}</span>
            {!!tokensBefore && !!tokensAfter && <span
              aria-label={t('contextTokensSaved').replace('{before}', size.format(tokensBefore)).replace('{after}', size.format(tokensAfter))}>
              {size.format(tokensBefore)} → {size.format(tokensAfter)} {t('contextTokens')}
            </span>}
            <span>· <time dateTime={card.at}>{time.format(new Date(card.at))}</time></span>
          </Button>
        </CollapsibleTrigger>
      </LabeledSeparator>
      <CollapsibleContent>
        <Card>
          <CardHeader>
            <CardTitle>{t('contextSummary')}</CardTitle>
            <CardDescription>{t('contextContinues')}</CardDescription>
          </CardHeader>
          <CardContent>
            <Stack gap="sm">
              {seeCitations && card.summary !== undefined ? <>
                <Markdown>{card.summary}</Markdown>
                <Stack direction="row" gap="sm" wrap align="center">
                  <Badge appearance="text">{t('contextKept')}</Badge>
                  <Badge>{t(files === 1 ? 'filesCountOne' : 'filesCount').replace('{n}', String(files))}</Badge>
                  <Badge>{t(sources === 1 ? 'contextSource' : 'contextSources').replace('{n}', String(sources))}</Badge>
                </Stack>
              </> : <CardDescription>{t('contextRestricted')}</CardDescription>}
              <CardDescription>{t('contextOriginals')}</CardDescription>
            </Stack>
          </CardContent>
        </Card>
      </CollapsibleContent>
    </Stack>
  </Collapsible>;
}

export function AgentSummaryCards({ cards, seeCitations, fresh }: { cards: ContextCompaction[]; seeCitations: boolean;
  /** The summary made in this session opens; one the user asked for also scrolls into view. */
  fresh?: Fresh }) {
  return cards.map(card => <SummaryDivider key={card.id} card={card} seeCitations={seeCitations} fresh={fresh} />);
}
