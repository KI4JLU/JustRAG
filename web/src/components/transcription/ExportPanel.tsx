import { useState } from 'react';
import { Braces, Captions, ChevronDown, Copy, Download, MessageSquareText, Sparkles } from 'lucide-react';
import {
  Button,
  ButtonGroup,
  Card,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  IconTile,
  Item,
  ItemContent,
  ItemDescription,
  ItemMedia,
  ItemTitle,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { copyToClipboard } from '../../utils/clipboard';
import { blockTitle, type SpeakerBlock } from './blocks';
import { documentDocx, documentPdf, markdownPlainText } from './exportDocuments';
import { jsonText, subtitlesText } from './exportFormats';
import { downloadBlob, fileNameWith, recordText, transcriptMarkdown, transcriptText } from './exportText';
import { SummaryPane } from './SummaryPane';
import { TemplateEditor } from './TemplateEditor';
import { TemplatePicker } from './TemplatePicker';
import { newTemplateDraft, templateDraft, type TemplateDraft } from './templateDraft';
import type { Segment } from './types';
import type { SummaryController } from './useSummary';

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
  /** The summary of this result: its templates and what the model wrote. */
  summary: SummaryController;
}

/**
 * The Export tab: what to export on the left, its preview and the download on the right. The
 * documents are made in the browser from the result: the full text (Word, PDF, Markdown, text),
 * subtitles (SRT, WebVTT) and the raw data (JSON); the format is chosen on the download button. The
 * summary, which starts the tab, is written by a model from a template (`SummaryPane`) and saved
 * like the full text.
 */
export function ExportPanel({ filename, language, duration, segments, blocks, speakerName, summary }: ExportPanelProps) {
  const { t, language: uiLanguage } = useTheme();
  const toast = useToast();
  const [document, setDocument] = useState<DocumentId>('summary');
  const [formats, setFormats] = useState<Record<DocumentId, ExportFormat>>({ summary: 'docx', full: 'docx', subtitles: 'srt', raw: 'json' });
  const [busy, setBusy] = useState(false);
  // „Ändern“ on the summary: the templates stand in the place of the preview until one is used or left.
  const [choosingTemplate, setChoosingTemplate] = useState(false);
  // „Neue Vorlage“ / „Anpassen“: the editor takes the whole tab until the template is saved or left.
  const [editing, setEditing] = useState<TemplateDraft | null>(null);
  const format = formats[document];
  const title = blockTitle(filename);

  const summaryMarkdown = summary.summary?.markdown ?? '';

  /** What the preview shows and the copy takes: the text of the document in the chosen format. */
  const preview = (() => {
    if (document === 'summary') return format === 'txt' ? markdownPlainText(summaryMarkdown) : summaryMarkdown;
    if (document === 'subtitles') return subtitlesText(segments, format === 'vtt' ? 'vtt' : 'srt');
    if (document === 'raw') return jsonText({ filename, language, duration }, segments);
    if (format === 'markdown') return transcriptMarkdown(title, blocks, speakerName);
    if (format === 'txt') return transcriptText(blocks, speakerName);
    // Word and PDF are formatted files: their preview is the record they are made from.
    return recordText(blocks, speakerName);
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
    <Item asChild variant={document === id ? 'selected' : 'outline'}>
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

  if (editing) {
    // What the placeholders stand for in the editor's preview: this transcript's own facts.
    const minutes = duration === null ? null : Math.round(duration / 60);
    const speakers = [...new Set(blocks.map((block) => speakerName(block).trim()).filter(Boolean))];
    const unknown = t('transcriptionUnknown');
    return (
      <TemplateEditor
        draft={editing}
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
    // The list of what to export is the narrow column, the preview the wide one (a quarter and the
    // rest): `Grid cols="aside"` is the other way round, a wide main column and a narrow side one.
    <div className="grid grid-cols-1 gap-stack-lg lg:grid-cols-[minmax(18rem,27%)_minmax(0,1fr)]">
      <Card>
        <div className="flex flex-col gap-stack-md p-4">
          {/* A small label, as in HAWKI, not a section title. */}
          <h2 className="m-0 text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
            {t('transcriptionExportChoose')}
          </h2>
          <div className="flex flex-col gap-stack-sm">
            <h3 className="m-0 mt-2 text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
              {t('transcriptionExportDocuments')}
            </h3>
            {choice('summary', <Sparkles aria-hidden="true" />, t('transcriptionExportSummary'), t('transcriptionExportSummaryHint'))}
            {choice('full', <MessageSquareText aria-hidden="true" />, t('transcriptionExportFull'), t('transcriptionExportFullHint'))}
            <h3 className="m-0 mt-4 text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
              {t('transcriptionExportVideo')}
            </h3>
            {choice('subtitles', <Captions aria-hidden="true" />, t('transcriptionExportSubtitles'), t('transcriptionExportSubtitlesHint'))}
            <h3 className="m-0 mt-4 text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
              {t('transcriptionExportData')}
            </h3>
            {choice('raw', <Braces aria-hidden="true" />, t('transcriptionExportRaw'), t('transcriptionExportRawHint'))}
          </div>
        </div>
      </Card>
      <Card className="flex flex-col overflow-hidden">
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
        <div className="border-b border-outline-variant px-6 py-4 text-xs font-semibold uppercase tracking-wider text-on-surface">
          {t('transcriptionExportPreview')}
        </div>
        {document === 'summary' ? (
          <SummaryPane controller={summary} onChangeTemplate={() => setChoosingTemplate(true)} />
        ) : (
          <pre
            // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrolling region must take the keyboard focus to be scrolled by it
            tabIndex={0}
            aria-label={t('transcriptionExportPreview')}
            className="m-0 max-h-[60vh] flex-1 overflow-auto whitespace-pre-wrap break-words p-6 font-mono text-sm text-on-surface"
          >
            {preview}
          </pre>
        )}
        <div className="mt-auto flex flex-col gap-3 border-t border-outline-variant bg-surface-container-low px-6 py-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
              {t('transcriptionExportDownloadAs')}
            </span>
            {document === 'summary' && summary.summary === null && (
              <span className="text-sm text-on-surface-variant">{t('transcriptionSummaryNotCreated')}</span>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <ButtonGroup className="min-w-0 flex-1">
              <Button type="button" className="flex-1" disabled={preview === '' || busy} onClick={() => void download()}>
                <Download aria-hidden="true" className="size-4" />
                {t('transcriptionExportDownload').replace('{format}', FORMAT_LABELS[format])}
              </Button>
              {options.length > 1 && (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button type="button" size="icon" aria-label={t('transcriptionExportChooseFormat')}>
                      <ChevronDown aria-hidden="true" className="size-4" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuRadioGroup
                      value={format}
                      onValueChange={(next) => setFormats((current) => ({ ...current, [document]: next as ExportFormat }))}
                    >
                      {options.map((option) => (
                        <DropdownMenuRadioItem key={option} value={option}>
                          {FORMAT_LABELS[option]}
                        </DropdownMenuRadioItem>
                      ))}
                    </DropdownMenuRadioGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
            </ButtonGroup>
            <Button type="button" variant="outline" disabled={preview === ''} onClick={() => void copy()}>
              <Copy aria-hidden="true" className="size-4" />
              {t('transcriptionExportCopy')}
            </Button>
          </div>
        </div>
          </>
        )}
      </Card>
    </div>
  );
}
