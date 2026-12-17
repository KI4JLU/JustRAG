import { ChevronRight, Sparkles, TriangleAlert } from 'lucide-react';
import {
  Alert,
  AlertDescription,
  AlertTitle,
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
import { TemplateIcon } from './TemplateIcon';
import { sectionHeadings } from './templateStructure';
import type { SummaryController } from './useSummary';

/** The sections a template writes, as headings over grey lines; a template without headings shows lines. */
function SectionLines({ headings }: { headings: readonly string[] }) {
  const shown = headings.length > 0 ? headings : [''];
  return shown.map((heading, index) => (
    <div key={`${heading}-${index}`} className="flex flex-col gap-2" aria-hidden="true">
      {heading ? <span className="text-sm font-medium text-on-surface">{heading}</span> : null}
      <Skeleton className="h-3 w-full" />
      <Skeleton className="h-3 w-2/3" />
    </div>
  ));
}

/** What a template will write, under „Das wird erstellt“. */
function WillContain({ headings }: { headings: readonly string[] }) {
  const { t } = useTheme();
  return (
    <div className="flex flex-col gap-stack-md">
      <LabeledSeparator>
        <Eyebrow tone="muted">{t('transcriptionSummaryWillContain')}</Eyebrow>
      </LabeledSeparator>
      <SectionLines headings={headings} />
    </div>
  );
}

/**
 * While the summary is written (the Atlas proposal): a notice with a spinner, then the document taking
 * shape — two lines for its head, then the template's sections, pulsing.
 */
function Writing({ headings }: { headings: readonly string[] }) {
  const { t } = useTheme();
  return (
    <div className="flex flex-col gap-stack-lg">
      <Alert tone="info" live="polite" icon={<Spinner size="lg" />}>
        <AlertTitle>{t('transcriptionSummaryWorking')}</AlertTitle>
        <AlertDescription>{t('transcriptionSummaryWorkingHint')}</AlertDescription>
      </Alert>
      <div className="flex flex-col gap-stack-md">
        <div className="flex flex-col gap-2" aria-hidden="true">
          <Skeleton className="h-3 w-full" />
          <Skeleton className="h-3 w-2/3" />
        </div>
        <SectionLines headings={headings} />
      </div>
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
   * The Export tab's example (no transcript of the user's): the template can be chosen and edited, and the
   * summary is of the example and not kept — offered but off while the server cannot write it.
   */
  sample?: boolean;
}) {
  const { t } = useTheme();
  const { templates, template, summary, status, canGenerate } = controller;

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
          <TemplateIcon className="size-4 shrink-0 text-on-surface-variant" />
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
        ) : status === 'generating' && template ? (
          <Writing headings={sectionHeadings(template)} />
        ) : summary ? (
          <div className="flex flex-col gap-stack-md">
            {/* The Atlas proposal: the example's summary says it is one, and that it is not kept. */}
            {sample ? <p className="m-0 text-sm text-on-surface-variant">{t('transcriptionSampleSummaryCaption')}</p> : null}
            <Markdown>{summary.markdown}</Markdown>
            {/* The Atlas proposal: the action in the accent colour, framed (DS primary-outline). */}
            <Button type="button" variant="primary-outline" className="self-start" disabled={status === 'generating'} onClick={controller.generate}>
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
              {/* 10px between the header, the button and „Das wird erstellt" (DS Empty: 24px), and 24px
                  inside on every screen (DS Empty: 48px from md). */}
              <Empty className="gap-2.5 md:p-6">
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
                  {!canGenerate ? (
                    // Offered as in the Atlas proposal, but off until the server can summarise the example.
                    <>
                      {/* As in the Atlas proposal: 320 × 44px (DS size control), 8px below the description. */}
                      <Button type="button" size="control" className="mt-2 w-80 max-w-full" disabled aria-describedby="transcription-sample-summary-soon">
                        <Sparkles aria-hidden="true" className="size-4" />
                        {t('transcriptionSampleSummaryCreate')}
                      </Button>
                      <p id="transcription-sample-summary-soon" className="m-0 text-sm text-on-surface-variant">
                        {t('transcriptionSampleSummarySoon')}
                      </p>
                    </>
                  ) : (
                    <Button type="button" size="control" className="mt-2 w-80 max-w-full" disabled={!template} onClick={controller.generate}>
                      <Sparkles aria-hidden="true" className="size-4" />
                      {t(sample ? 'transcriptionSampleSummaryCreate' : 'transcriptionSummaryCreate')}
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
