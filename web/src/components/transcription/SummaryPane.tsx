import { useState } from 'react';
import { ChevronRight, FileText, Sparkles, TriangleAlert } from 'lucide-react';
import {
  Alert,
  AlertDescription,
  Button,
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
  Item,
  ItemActions,
  ItemContent,
  ItemMedia,
  ItemTitle,
  Markdown,
  Separator,
  Skeleton,
  Spinner,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { TemplateDialog } from './TemplateDialog';
import { sectionHeadings } from './templateStructure';
import type { SummaryController } from './useSummary';

/** The sections a template will write, as headings over grey lines: „Das wird erstellt“. */
function WillContain({ headings }: { headings: readonly string[] }) {
  const { t } = useTheme();
  // A template without section headings (the standard protocol) shows a few lines of text.
  const shown = headings.length > 0 ? headings : [''];
  return (
    <div className="flex flex-col gap-stack-md">
      <div className="flex items-center gap-3">
        <Separator className="flex-1" />
        <span className="text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
          {t('transcriptionSummaryWillContain')}
        </span>
        <Separator className="flex-1" />
      </div>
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
 * The summary in the Export tab: the template (and its change), then what stands there: nothing yet
 * with what will be written, the wait, the failure, or the finished summary formatted as Markdown.
 */
export function SummaryPane({ controller }: { controller: SummaryController }) {
  const { t } = useTheme();
  const [choosing, setChoosing] = useState(false);
  const { templates, template, summary, status } = controller;

  return (
    <>
      <div className="flex flex-col gap-2 border-b border-outline-variant bg-surface-container-low px-6 py-4">
        <span className="text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
          {t('transcriptionTemplateLabel')}
        </span>
        <Item asChild variant="outline" size="sm">
          {/* eslint-disable-next-line design-system/no-raw-ui-elements -- the DS Item as a button (its `asChild`) */}
          <button
            type="button"
            disabled={templates.status !== 'ready' || templates.list.length === 0}
            onClick={() => setChoosing(true)}
          >
            <ItemMedia>
              <FileText aria-hidden="true" className="size-4" />
            </ItemMedia>
            <ItemContent>
              <ItemTitle>{template?.name ?? (templates.status === 'error' ? t('transcriptionTemplatesFailed') : t('transcriptionTemplateNone'))}</ItemTitle>
            </ItemContent>
            <ItemActions className="text-primary">
              {t('transcriptionTemplateChange')}
              <ChevronRight aria-hidden="true" className="size-4" />
            </ItemActions>
          </button>
        </Item>
      </div>

      <div className="max-h-[60vh] flex-1 overflow-auto p-6">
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
              <Empty>
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <Sparkles aria-hidden="true" />
                  </EmptyMedia>
                  <EmptyTitle>{t('transcriptionSummaryEmptyTitle')}</EmptyTitle>
                  <EmptyDescription>
                    {template ? t('transcriptionSummaryEmptyHint').replace('{name}', template.name) : t('transcriptionTemplateNone')}
                  </EmptyDescription>
                </EmptyHeader>
                <EmptyContent>
                  {status === 'generating' ? (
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

      <TemplateDialog
        open={choosing}
        templates={templates.list}
        selectedId={template?.id ?? null}
        onSelect={controller.selectTemplate}
        onDelete={controller.deleteTemplate}
        onClose={() => setChoosing(false)}
      />
    </>
  );
}
