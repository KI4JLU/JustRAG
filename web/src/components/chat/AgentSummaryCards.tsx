import { Accordion, AccordionContent, AccordionItem, AccordionTrigger, Card, CardContent, CardDescription,
  Separator, Stack } from '@ki4jlu/design-system';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { useTheme } from '../../contexts/ThemeContext';
import type { ContextCompaction } from '../../hooks/useAgentContext';

// Markdown only: raw HTML in a summary stays text and no image is loaded.
const REMARK = [remarkGfm];
const DISALLOWED = ['img'];

export function AgentSummaryCards({ cards, seeCitations }: { cards: ContextCompaction[]; seeCitations: boolean }) {
  const { t, language } = useTheme();
  const time = new Intl.DateTimeFormat(language, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
  return cards.map(card => {
    const { messages, files, sources } = card.counts;
    const divider = t(messages === 1 ? 'contextDividerOne' : 'contextDivider').replace('{n}', String(messages));
    return <Stack key={card.id} gap="sm" className="transcript-row">
      <Separator />
      <small>{divider} · <time dateTime={card.at}>{time.format(new Date(card.at))}</time></small>
      <Card><CardContent>
        <Accordion type="single" collapsible>
          <AccordionItem value={card.id}>
            <AccordionTrigger aria-label={t('contextSummary')} aria-describedby={`context-summary-description-${card.id}`}>
              <Stack asChild gap="none" align="start"><span>
                <span>{t('contextSummary')}</span>
                <small id={`context-summary-description-${card.id}`}>{t('contextContinues')}</small>
              </span></Stack>
            </AccordionTrigger>
            <AccordionContent>
              <Stack gap="sm">
                {seeCitations && card.summary !== undefined ? <>
                  <div className="markdown-content break-words">
                    <ReactMarkdown remarkPlugins={REMARK} disallowedElements={DISALLOWED} unwrapDisallowed>{card.summary}</ReactMarkdown>
                  </div>
                  <CardDescription>{t('contextRetained')
                    .replace('{files}', t(files === 1 ? 'filesCountOne' : 'filesCount').replace('{n}', String(files)))
                    .replace('{sources}', t(sources === 1 ? 'contextSource' : 'contextSources').replace('{n}', String(sources)))}</CardDescription>
                </> : <p>{t('contextRestricted')}</p>}
                <CardDescription>{t('contextOriginals')}</CardDescription>
              </Stack>
            </AccordionContent>
          </AccordionItem>
        </Accordion>
      </CardContent></Card>
    </Stack>;
  });
}
