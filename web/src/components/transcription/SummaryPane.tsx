import { ChevronRight, FileUser, Sparkles, TriangleAlert } from 'lucide-react';
import {
  Alert,
  AlertDescription,
  Button,
  CardStrip,
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
  Eyebrow,
  IconTile,
  LabeledSeparator,
  Markdown,
  Skeleton,
  Spinner,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { sectionHeadings } from './templateStructure';
import type { SummaryController } from './useSummary';

/** The sections a template will write, as headings over grey lines: „Das wird erstellt“. */
function WillContain({ headings }: { headings: readonly string[] }) {
  const { t } = useTheme();
  // A template without section headings (the standard protocol) shows a few lines of text.
  const shown = headings.length > 0 ? headings : [''];
  return (
    <div className="flex flex-col gap-stack-md">
      <LabeledSeparator>
        <Eyebrow tone="muted">{t('transcriptionSummaryWillContain')}</Eyebrow>
      </LabeledSeparator>
      {shown.map((heading, index) => (
        <div key={`${heading}-${index}`} className="flex flex-col gap-2" aria-hidden="true">
          {heading ? <span className="font-medium text-on-surface">{heading}</span> : null}
          <Skeleton className="h-3 w-full" />
          <Skeleton className="h-3 w-2/3" />
        </div>
      ))}
    </div>
  );
}

/**
 * The summary in the Export tab: the template (and its change, which opens `TemplatePicker` in the
 * place of the preview, see `ExportPanel`), then what stands there: nothing yet
 * with what will be written, the wait, the failure, or the finished summary formatted as Markdown.
 */
export function SummaryPane({
  controller,
  onChangeTemplate,
  sample = false,
}: {
  controller: SummaryController;
  onChangeTemplate: () => void;
  /**
   * The Export tab's example (no transcript of the user's): the template can be chosen and edited, the
   * example summary is offered but not yet written (it needs the server), and says so.
   */
  sample?: boolean;
}) {
  const { t } = useTheme();
  const { templates, template, summary, status } = controller;

  return (
    <>
      <CardStrip tone="muted" className="flex flex-col gap-2">
        <Eyebrow tone="muted">{t('transcriptionTemplateLabel')}</Eyebrow>
        {/* As ki-chat's template field: a white, framed button on the tinted strip (DS Button `outline`). */}
        <Button
          type="button"
          variant="outline"
          className="w-full justify-start"
          disabled={templates.status !== 'ready' || templates.list.length === 0}
          onClick={onChangeTemplate}
        >
          {/* A template is a document of the user's: a file with a person (the Atlas proposal's icon). */}
          <FileUser aria-hidden="true" className="size-4 shrink-0 text-on-surface-variant" />
          {/* The name and „Ändern" at 14px (the Atlas proposal), on the button's own height. */}
          <span className="min-w-0 flex-1 truncate text-left text-sm font-semibold">
            {template?.name ?? (templates.status === 'error' ? t('transcriptionTemplatesFailed') : t('transcriptionTemplateNone'))}
          </span>
          <span className="flex shrink-0 items-center gap-1 text-sm text-primary">
            {t('transcriptionTemplateChange')}
            <ChevronRight aria-hidden="true" className="size-4" />
          </span>
        </Button>
      </CardStrip>

      {/* The card's middle: it scrolls inside the card (ki-chat), the template above and the download below stay. */}
      <div className="min-h-0 flex-1 overflow-auto p-6">
        {templates.status === 'loading' ? (
          <Skeleton className="h-24 w-full" />
        ) : summary ? (
          <div className="flex flex-col gap-stack-md">
            <Markdown>{summary.markdown}</Markdown>
            <Button type="button" variant="outline" className="self-start" disabled={status === 'generating'} onClick={controller.generate}>
              <Sparkles aria-hidden="true" className="size-4" />
              {t('transcriptionSummaryRecreate')}
            </Button>
          </div>
        ) : (
          <div className="flex flex-col gap-stack-lg">
            {status === 'failed' && (
              <Alert tone="warning" icon={<TriangleAlert />}>
                <AlertDescription>{t('transcriptionSummaryFailed')}</AlertDescription>
              </Alert>
            )}
            {/* What will be made stands inside the same dashed frame as the empty state. */}
            <div className="rounded-xl border border-dashed border-outline">
              {/* 10px between the header, the button and „Das wird erstellt" (DS Empty: 24px). */}
              <Empty className="gap-2.5">
                {/* The description on two lines, 388px wide and 37px high (the Atlas proposal): 13px on an
                    18.5px line; the header is let out from the DS 384px to hold it. */}
                <EmptyHeader className="max-w-[388px]">
                  {/* As in the Atlas proposal: a 56px circle in the primary tint (DS IconTile 2xl, tint). */}
                  <EmptyMedia>
                    <IconTile size="2xl" shape="circle" tone="tint">
                      <Sparkles aria-hidden="true" />
                    </IconTile>
                  </EmptyMedia>
                  <EmptyTitle>{t('transcriptionSummaryEmptyTitle')}</EmptyTitle>
                  <EmptyDescription className="w-[388px] max-w-full text-[0.8125rem] leading-[18.5px]">
                    {template
                      ? t(sample ? 'transcriptionSampleSummaryHint' : 'transcriptionSummaryEmptyHint').replace('{name}', template.name)
                      : t('transcriptionTemplateNone')}
                  </EmptyDescription>
                </EmptyHeader>
                <EmptyContent>
                  {sample ? (
                    // Offered as in the Atlas proposal, but off until the server can summarise the example.
                    <>
                      <Button type="button" disabled aria-describedby="transcription-sample-summary-soon">
                        <Sparkles aria-hidden="true" className="size-4" />
                        {t('transcriptionSampleSummaryCreate')}
                      </Button>
                      <p id="transcription-sample-summary-soon" className="m-0 text-sm text-on-surface-variant">
                        {t('transcriptionSampleSummarySoon')}
                      </p>
                    </>
                  ) : status === 'generating' ? (
                    <Spinner label={t('transcriptionSummaryWorking')} />
                  ) : (
                    <Button type="button" disabled={!template} onClick={controller.generate}>
                      <Sparkles aria-hidden="true" className="size-4" />
                      {t('transcriptionSummaryCreate')}
                    </Button>
                  )}
                </EmptyContent>
                {template ? (
                  <div className="w-full text-left">
                    <WillContain headings={sectionHeadings(template)} />
                  </div>
                ) : null}
              </Empty>
            </div>
          </div>
        )}
      </div>
    </>
  );
}
