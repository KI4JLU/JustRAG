import { useId, useState, type ReactNode } from 'react';
import { ChevronDown, ChevronRight, ChevronUp, ClosedCaption, Code, Copy, Download, MessagesSquare, RefreshCw, SlidersHorizontal, Summary } from 'lucide-react';
import {
  Alert,
  AlertAction,
  AlertDescription,
  Button,
  ButtonGroup,
  ButtonGroupSeparator,
  Card,
  Checkbox,
  CardStrip,
  Eyebrow,
  Grid,
  IconAction,
  IconTile,
  Item,
  ItemContent,
  ItemDescription,
  ItemMedia,
  ItemTitle,
  Label,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useModalContext } from '../../contexts/ModalContext';
import { copyToClipboard } from '../../utils/clipboard';
import { blockTitle, type SpeakerBlock } from './blocks';
import { documentDocx, documentPdf, markdownPlainText } from './exportDocuments';
import { jsonText, subtitlesText } from './exportFormats';
import { downloadBlob, fileNameWith } from './exportText';
import { FormatEditor } from './FormatEditor';
import { FormattedTranscript } from './FormattedTranscript';
import { formatBlocks, formattedMarkdown, formattedText } from './transcriptFormat';
import { SummaryPane } from './SummaryPane';
import { TemplateEditor } from './TemplateEditor';
import { TemplatePicker } from './TemplatePicker';
import { newTemplateDraft, templateDraft, type TemplateDraft } from './templateDraft';
import type { Segment } from './types';
import type { SummaryController } from './useSummary';
import type { FormatController } from './useTranscriptFormat';

type DocumentId = 'summary' | 'full' | 'subtitles' | 'raw';
type ExportFormat = 'docx' | 'pdf' | 'markdown' | 'txt' | 'srt' | 'vtt' | 'json';

/** What a document can be saved as, the first being what it starts with. */
const FORMATS: Record<DocumentId, readonly ExportFormat[]> = {
  summary: ['docx', 'pdf', 'markdown', 'txt'],
  full: ['docx', 'pdf', 'markdown', 'txt'],
  subtitles: ['srt', 'vtt'],
  raw: ['json'],
};

/** The format's name on buttons (`Als DOCX herunterladen`). */
const FORMAT_LABELS: Record<ExportFormat, string> = {
  docx: 'DOCX',
  pdf: 'PDF',
  markdown: 'Markdown',
  txt: 'TXT',
  srt: 'SRT',
  vtt: 'WebVTT',
  json: 'JSON',
};

const FORMAT_EXTENSIONS: Record<ExportFormat, string> = {
  docx: 'docx',
  pdf: 'pdf',
  markdown: 'md',
  txt: 'txt',
  srt: 'srt',
  vtt: 'vtt',
  json: 'json',
};

const FORMAT_TYPES: Record<ExportFormat, string> = {
  docx: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  pdf: 'application/pdf',
  markdown: 'text/markdown;charset=utf-8',
  txt: 'text/plain;charset=utf-8',
  srt: 'application/x-subrip;charset=utf-8',
  vtt: 'text/vtt;charset=utf-8',
  json: 'application/json;charset=utf-8',
};

export interface ExportPanelProps {
  filename: string;
  language: string | null;
  duration: number | null;
  segments: readonly Segment[];
  blocks: readonly SpeakerBlock[];
  speakerName: (block: SpeakerBlock) => string;
  /** The speaker's colour, as a CSS colour (`speakerColor`). */
  colorOf: (block: SpeakerBlock) => string;
  /** The summary of this result: its templates and what the model wrote. */
  summary: SummaryController;
  /** The full transcript's layout (ki-chat's „Formatierung“). */
  formatting: FormatController;
  /**
   * The example before the user has a transcript (`/transcription/export`, the Atlas proposal): a notice
   * over the preview, „(Beispiel)" in its title, the summary offered but not written, and no download
   * or copy — the example is never handed out as a file.
   */
  sample?: boolean;
  /** „Audio hinzufügen" in the example's notice: back to the recording page. */
  onAddAudio?: () => void;
}

/**
 * One group of the documents („Dokumente", „Video", „Daten"), as in the Atlas proposal: its name as a
 * small muted DS eyebrow on an h3, then its choices; no rule between the groups. A labelled section,
 * so the group is named by its title.
 */
function ChoiceGroup({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    // The group's name 12px further down (`margin: 12px 0 0`, the Atlas proposal), 8px to its choices.
    <section aria-labelledby={id} className="flex flex-col gap-2">
      <Eyebrow asChild tone="muted">
        <h3 id={id} className="m-0 mt-3">
          {title}
        </h3>
      </Eyebrow>
      {children}
    </section>
  );
}

/** A document's name in the list and in the example's preview title. */
const DOCUMENT_KEYS: Record<DocumentId, string> = {
  summary: 'transcriptionExportSummary',
  full: 'transcriptionExportFull',
  subtitles: 'transcriptionExportSubtitles',
  raw: 'transcriptionExportRaw',
};

/**
 * The Export tab: what to export on the left, its preview and the download on the right. The
 * documents are made in the browser from the result: the full text (Word, PDF, Markdown, text),
 * subtitles (SRT, WebVTT) and the raw data (JSON); the format is chosen on the download button. The
 * summary, which starts the tab, is written by a model from a template (`SummaryPane`) and saved
 * like the full text.
 */
export function ExportPanel({
  filename,
  language,
  duration,
  segments,
  blocks,
  speakerName,
  colorOf,
  summary,
  formatting,
  sample = false,
  onAddAudio,
}: ExportPanelProps) {
  const { t, language: uiLanguage } = useTheme();
  const toast = useToast();
  const { showConfirm } = useModalContext();
  const [document, setDocument] = useState<DocumentId>('summary');
  const [formats, setFormats] = useState<Record<DocumentId, ExportFormat>>({ summary: 'docx', full: 'docx', subtitles: 'srt', raw: 'json' });
  const [busy, setBusy] = useState(false);
  // The chevron beside the download shows the formats as a row of chips above it (ki-chat, the Atlas proposal).
  const [formatsOpen, setFormatsOpen] = useState(false);
  const formatsId = useId();
  // „Ändern“ on the summary: the templates stand in the place of the preview until one is used or left.
  const [choosingTemplate, setChoosingTemplate] = useState(false);
  // „Neue Vorlage“ / „Anpassen“: the editor takes the whole tab until the template is saved or left.
  const [editing, setEditing] = useState<TemplateDraft | null>(null);
  // „Ändern“ on the full text's formatting: „Formatierung anpassen“ takes the whole tab until left.
  const [adjustingFormat, setAdjustingFormat] = useState(false);
  // „Sprechernamen" over the subtitles: the speaker before each cue, or the words alone.
  const [subtitleNames, setSubtitleNames] = useState(true);
  const subtitleNamesId = useId();
  const format = formats[document];
  const title = blockTitle(filename);

  // While a summary is written again its old text is hidden, so it is neither downloaded nor copied.
  const summaryMarkdown = summary.status === 'generating' ? '' : (summary.summary?.markdown ?? '');
  // ↻ writes the summary again: only a finished one, not while one is being written.
  const canRegenerate = document === 'summary' && summary.summary !== null && summary.status !== 'generating';

  const regenerate = async (): Promise<void> => {
    if (!summary.summary || !summary.template) return;
    // The example's summary is not kept: nothing is lost, so nothing to ask.
    if (sample) {
      summary.generate();
      return;
    }
    const time = new Date(summary.summary.generatedAt).toLocaleString(uiLanguage === 'de' ? 'de-DE' : 'en-GB', {
      dateStyle: 'short',
      timeStyle: 'short',
    });
    const confirmed = await showConfirm(
      t('transcriptionSummaryRegenerateConfirm').replace('{time}', time).replace('{name}', summary.template.name),
      t('transcriptionSummaryRegenerateTitle'),
      { tone: 'destructive', confirmLabel: t('transcriptionSummaryRegenerateAction') },
    );
    if (confirmed) summary.generate();
  };

  // The full text as its formatting lays it out: the preview, and what its files and the copy are made from.
  const formatted = formatBlocks(blocks, formatting.format, speakerName, (n) => t('transcriptionFormatAnonymous').replace('{n}', String(n)));
  const formatName = formatting.own?.name ?? (formatting.preset ? t(`transcriptionFormatPreset_${formatting.preset}`) : t('transcriptionFormatCustom'));

  /** What the preview shows and the copy takes: the text of the document in the chosen format. */
  const preview = (() => {
    if (document === 'summary') return format === 'txt' ? markdownPlainText(summaryMarkdown) : summaryMarkdown;
    if (document === 'subtitles') return subtitlesText(segments, format === 'vtt' ? 'vtt' : 'srt', subtitleNames);
    if (document === 'raw') return jsonText({ filename, language, duration }, segments);
    if (format === 'markdown') return formattedMarkdown(title, formatted);
    // TXT, and the record Word and PDF are made from (a block's head line is set bold there).
    return formattedText(formatted);
  })();

  /** The file of the chosen format: Word and PDF are made on demand, the others are the preview. */
  const makeFile = async (): Promise<Blob> => {
    if (document === 'summary' && format === 'docx') return documentDocx(preview, title, true);
    if (document === 'summary' && format === 'pdf') return documentPdf(preview, title, true);
    if (document === 'full' && format === 'docx') return documentDocx(preview, title, false);
    if (document === 'full' && format === 'pdf') return documentPdf(preview, title, false);
    return new Blob([preview], { type: FORMAT_TYPES[format] });
  };

  const download = async (): Promise<void> => {
    setBusy(true);
    try {
      downloadBlob(fileNameWith(filename, FORMAT_EXTENSIONS[format]), await makeFile());
    } catch {
      toast.error(t('transcriptionExportFailed'));
    } finally {
      setBusy(false);
    }
  };

  const copy = async (): Promise<void> => {
    // A summary is copied as the text its preview reads as, not with its Markdown signs.
    const text = document === 'summary' ? markdownPlainText(summaryMarkdown) : preview;
    if (await copyToClipboard(text)) toast.success(t('transcriptionCopied'));
    else toast.error(t('transcriptionCopyFailed'));
  };

  const choice = (id: DocumentId, icon: React.ReactNode, name: string, description: string) => (
    // DS `compact`: a 14px title and a 12px description in the 300px column.
    <Item asChild size="compact" variant={document === id ? 'selected' : 'outline'}>
      {/* eslint-disable-next-line design-system/no-raw-ui-elements -- the DS Item as a button (its `asChild`) */}
      <button
        type="button"
        aria-pressed={document === id}
        onClick={() => {
          setDocument(id);
          setChoosingTemplate(false);
        }}
      >
        <ItemMedia>
          <IconTile tone={document === id ? 'solid' : 'neutral'} size="md">
            {icon}
          </IconTile>
        </ItemMedia>
        <ItemContent>
          <ItemTitle>{name}</ItemTitle>
          <ItemDescription>{description}</ItemDescription>
        </ItemContent>
      </button>
    </Item>
  );

  const options = FORMATS[document];

  if (adjustingFormat) {
    return (
      <FormatEditor
        formatting={formatting}
        blocks={blocks}
        speakerName={speakerName}
        colorOf={colorOf}
        onBack={() => setAdjustingFormat(false)}
      />
    );
  }

  if (editing) {
    // What the placeholders stand for in the editor's preview: this transcript's own facts.
    const minutes = duration === null ? null : Math.round(duration / 60);
    const speakers = [...new Set(blocks.map((block) => speakerName(block).trim()).filter(Boolean))];
    const unknown = t('transcriptionUnknown');
    return (
      <TemplateEditor
        draft={editing}
        onPreview={summary.previewTemplate}
        values={{
          title,
          date: new Date().toLocaleDateString(uiLanguage === 'de' ? 'de-DE' : 'en-GB'),
          participants: speakers.length > 0 ? speakers.join(', ') : unknown,
          duration: minutes === null ? unknown : t('transcriptionMinutes').replace('{minutes}', String(Math.max(1, minutes))),
        }}
        onSave={async (draft) => {
          const saved = await summary.saveTemplate(draft);
          if (!saved) return false;
          // As in the chooser: the saved template is the one in use, and the tab shows the summary again.
          setEditing(null);
          setChoosingTemplate(false);
          toast.success(t('transcriptionTemplateSaved'));
          return true;
        }}
        onBack={() => {
          setEditing(null);
          setChoosingTemplate(true);
        }}
      />
    );
  }

  return (
    // The list of what to export is the fixed column (300px, DS `--grid-aside-width`; 18rem by
    // default), the preview takes the rest.
    <Grid cols="aside-start" gap="lg" style={{ '--grid-aside-width': '300px' } as React.CSSProperties}>
      {/* 622px high (the Atlas proposal), at least: a longer list grows the card instead of being cut. */}
      <Card className="min-h-[622px]">
        {/* What to export, in titled groups (`ChoiceGroup`, a DS eyebrow over the choices). */}
        <div className="flex flex-col gap-stack-md p-4">
          {/* The column's visible heading, as in the Atlas proposal: the DS eyebrow on an h2. */}
          <Eyebrow asChild>
            <h2 className="m-0">{t('transcriptionExportChoose')}</h2>
          </Eyebrow>
          <ChoiceGroup title={t('transcriptionExportDocuments')}>
            {/* The icons are ki-chat's: a list with an arrow, two speech bubbles, „CC", angle brackets. */}
            {choice('summary', <Summary aria-hidden="true" />, t(DOCUMENT_KEYS.summary), t('transcriptionExportSummaryHint'))}
            {choice('full', <MessagesSquare aria-hidden="true" />, t(DOCUMENT_KEYS.full), t('transcriptionExportFullHint'))}
          </ChoiceGroup>
          <ChoiceGroup title={t('transcriptionExportVideo')}>
            {choice('subtitles', <ClosedCaption aria-hidden="true" />, t(DOCUMENT_KEYS.subtitles), t('transcriptionExportSubtitlesHint'))}
          </ChoiceGroup>
          <ChoiceGroup title={t('transcriptionExportData')}>
            {choice('raw', <Code aria-hidden="true" />, t(DOCUMENT_KEYS.raw), t('transcriptionExportRawHint'))}
          </ChoiceGroup>
        </div>
      </Card>
      {/* As in ki-chat: as high as the list beside it (622px), the preview scrolling inside it, so the
          download at its foot is always in view; the template picker too, its cards scrolling. */}
      <Card className="flex h-[622px] flex-col overflow-hidden">
        {document === 'summary' && choosingTemplate ? (
          <TemplatePicker
            templates={summary.templates.list}
            selectedId={summary.template?.id ?? null}
            onUse={(id) => {
              summary.selectTemplate(id);
              setChoosingTemplate(false);
            }}
            onDelete={summary.deleteTemplate}
            onNew={() =>
              setEditing(
                newTemplateDraft({
                  name: t('transcriptionTemplateNewName'),
                  datesLine: t('transcriptionTemplateNewDatesLine'),
                  sectionHeading: t('transcriptionTemplateSection_summary_heading'),
                  sectionInstruction: t('transcriptionTemplateSection_summary_instruction'),
                }),
              )
            }
            onAdapt={(template) => setEditing(templateDraft(template, (name) => t('transcriptionTemplateCopyName').replace('{name}', name)))}
            onBack={() => setChoosingTemplate(false)}
          />
        ) : (
          <>
        {sample && (
          // What the user looks at is an example: said first, as a band across the card's top (DS Alert
          // `strip`, the Atlas proposal), with the way to their own audio at its end.
          <Alert tone="info" layout="strip">
            <AlertDescription>
              <strong>{t('transcriptionSampleTitle')}</strong> {t('transcriptionSampleNotice')}
            </AlertDescription>
            {onAddAudio && (
              <AlertAction>
                {/* DS `ghost-primary` + `control`: 14px in the primary colour, a quiet fill on hover instead of
                    an underline (the Atlas proposal), the 44px target. `-mr-5` gives back its side padding,
                    so the label ends at the strip's inset. */}
                <Button type="button" variant="ghost-primary" size="control" className="-mr-5" onClick={onAddAudio}>
                  {t('transcriptionSampleAddAudio')}
                </Button>
              </AlertAction>
            )}
          </Alert>
        )}
        {/* The preview's title and, at its end, the Atlas proposal's ↻: it writes a finished summary again
            (after a question, the summary it replaces is gone); with nothing to write again it is off —
            the other documents are made from the transcript and always current. */}
        <CardStrip className="flex items-center justify-between gap-4 py-2.5">
          <Eyebrow>
            {sample ? t('transcriptionSamplePreview').replace('{document}', t(DOCUMENT_KEYS[document])) : t('transcriptionExportPreview')}
          </Eyebrow>
          <IconAction
            size="icon-sm"
            variant="ghost"
            label={t(canRegenerate ? 'transcriptionSummaryRegenerate' : 'transcriptionPreviewRefresh')}
            disabled={!canRegenerate}
            onClick={() => void regenerate()}
          >
            <RefreshCw aria-hidden="true" className="size-4" />
          </IconAction>
        </CardStrip>
        {document === 'summary' ? (
          <SummaryPane controller={summary} onChangeTemplate={() => setChoosingTemplate(true)} sample={sample} />
        ) : document === 'full' ? (
          <>
            {/* The Atlas proposal: the formatting as the summary's template — a framed button on the tinted
                strip, „Ändern“ opening „Formatierung anpassen“. */}
            <CardStrip tone="muted" className="flex flex-col gap-2">
              <Eyebrow tone="muted">{t('transcriptionFormatLabel')}</Eyebrow>
              <Button type="button" variant="outline" className="w-full justify-start" onClick={() => setAdjustingFormat(true)}>
                <SlidersHorizontal aria-hidden="true" className="size-4 shrink-0 text-on-surface-variant" />
                <span className="min-w-0 flex-1 truncate text-left text-sm font-semibold">{formatName}</span>
                <span className="flex shrink-0 items-center gap-1 text-sm text-primary">
                  {t('transcriptionTemplateChange')}
                  <ChevronRight aria-hidden="true" className="size-4" />
                </span>
              </Button>
            </CardStrip>
            <div
              // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrolling region must take the keyboard focus to be scrolled by it
              tabIndex={0}
              role="region"
              aria-label={t('transcriptionExportPreview')}
              className="min-h-0 flex-1 overflow-auto p-6"
            >
              <FormattedTranscript blocks={formatted} format={formatting.format} colorOf={colorOf} />
            </div>
          </>
        ) : (
          <>
            {document === 'subtitles' && (
              // The Atlas proposal: a strip under the preview's title with the subtitles' one choice.
              <CardStrip tone="muted" className="flex flex-wrap items-center gap-6 py-3.5">
                <span className="inline-flex items-center gap-2.5">
                  <Checkbox
                    id={subtitleNamesId}
                    checked={subtitleNames}
                    onCheckedChange={(next) => setSubtitleNames(next === true)}
                  />
                  <Label htmlFor={subtitleNamesId} className="cursor-pointer text-sm font-normal text-on-surface">
                    {t('transcriptionFormatSpeakers')}
                  </Label>
                </span>
              </CardStrip>
            )}
            <pre
              // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrolling region must take the keyboard focus to be scrolled by it
              tabIndex={0}
              aria-label={t('transcriptionExportPreview')}
              className="m-0 min-h-0 flex-1 overflow-auto whitespace-pre-wrap break-words p-6 font-mono text-sm text-on-surface"
            >
              {preview}
            </pre>
          </>
        )}
        <CardStrip divider="top" tone="muted" className="mt-auto flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Eyebrow tone="muted">{t('transcriptionExportDownloadAs')}</Eyebrow>
            {/* Why the download is off, at 12px beside the eyebrow (the Atlas proposal, ki-chat). */}
            {sample ? (
              <span className="text-xs text-on-surface-variant">{t('transcriptionSampleDownloadLater')}</span>
            ) : (
              document === 'summary' &&
              summary.summary === null && <span className="text-xs text-on-surface-variant">{t('transcriptionSummaryNotCreated')}</span>
            )}
          </div>
          {formatsOpen && (
            // The formats of the document, one pick each (DS Button `chip`, `aria-pressed`); the preview
            // follows the choice, on the example too.
            <div id={formatsId} role="group" aria-label={t('transcriptionExportChooseFormat')} className="flex flex-wrap gap-2">
              {options.map((option) => (
                <Button
                  key={option}
                  type="button"
                  variant="chip"
                  aria-pressed={option === format}
                  onClick={() => setFormats((current) => ({ ...current, [document]: option }))}
                >
                  {FORMAT_LABELS[option]}
                </Button>
              ))}
            </div>
          )}
          <div className="flex flex-wrap items-center gap-3">
            <ButtonGroup className="min-w-0 flex-1">
              {/* DS `control`: 44px with 14px text; the chevron beside it stretches to the same height (the
                  group's `items-stretch`), and „Kopieren" takes the same size. */}
              <Button type="button" size="control" className="flex-1" disabled={sample || preview === '' || busy} onClick={() => void download()}>
                <Download aria-hidden="true" className="size-4" />
                {t('transcriptionExportDownload').replace('{format}', FORMAT_LABELS[format])}
              </Button>
              {/* The Atlas proposal: a thin rule in the text colour, then the 44px chevron — for every document,
                  so the row of formats shows what a file is made as, even when there is one (JSON). */}
              <ButtonGroupSeparator className="bg-on-primary/30" />
              {/* Opens and closes the row of formats above (a disclosure: `aria-expanded`, `aria-controls`). */}
              <Button
                type="button"
                size="icon"
                className="w-11"
                aria-label={t('transcriptionExportChooseFormat')}
                aria-expanded={formatsOpen}
                aria-controls={formatsOpen ? formatsId : undefined}
                onClick={() => setFormatsOpen((open) => !open)}
              >
                {formatsOpen ? <ChevronUp aria-hidden="true" className="size-4" /> : <ChevronDown aria-hidden="true" className="size-4" />}
              </Button>
            </ButtonGroup>
            <Button type="button" variant="outline" size="control" disabled={sample || preview === ''} onClick={() => void copy()}>
              <Copy aria-hidden="true" className="size-4" />
              {t('transcriptionExportCopy')}
            </Button>
          </div>
        </CardStrip>
          </>
        )}
      </Card>
    </Grid>
  );
}
