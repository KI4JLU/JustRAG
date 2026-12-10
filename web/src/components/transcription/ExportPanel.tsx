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
  Grid,
  IconTile,
  Item,
  ItemContent,
  ItemDescription,
  ItemMedia,
  ItemTitle,
  PanelSection,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { copyToClipboard } from '../../utils/clipboard';
import { blockTitle, type SpeakerBlock } from './blocks';
import { documentDocx, documentPdf } from './exportDocuments';
import { jsonText, subtitlesText } from './exportFormats';
import { downloadBlob, fileNameWith, recordText, transcriptMarkdown, transcriptText } from './exportText';
import type { Segment } from './types';

type DocumentId = 'full' | 'subtitles' | 'raw';
type ExportFormat = 'docx' | 'pdf' | 'markdown' | 'txt' | 'srt' | 'vtt' | 'json';

/** What a document can be saved as, the first being what it starts with. */
const FORMATS: Record<DocumentId, readonly ExportFormat[]> = {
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
}

/**
 * The Export tab: what to export on the left, its preview and the download on the right. The
 * documents are made in the browser from the result: the full text (Word, PDF, Markdown, text),
 * subtitles (SRT, WebVTT) and the raw data (JSON); the format is chosen on the download button. The
 * AI summary needs the server and is not offered yet.
 */
export function ExportPanel({ filename, language, duration, segments, blocks, speakerName }: ExportPanelProps) {
  const { t } = useTheme();
  const toast = useToast();
  const [document, setDocument] = useState<DocumentId>('full');
  const [formats, setFormats] = useState<Record<DocumentId, ExportFormat>>({ full: 'docx', subtitles: 'srt', raw: 'json' });
  const [busy, setBusy] = useState(false);
  const format = formats[document];
  const title = blockTitle(filename);

  /** What the preview shows and the copy takes: the text of the document in the chosen format. */
  const preview = (() => {
    if (document === 'subtitles') return subtitlesText(segments, format === 'vtt' ? 'vtt' : 'srt');
    if (document === 'raw') return jsonText({ filename, language, duration }, segments);
    if (format === 'markdown') return transcriptMarkdown(title, blocks, speakerName);
    if (format === 'txt') return transcriptText(blocks, speakerName);
    // Word and PDF are formatted files: their preview is the record they are made from.
    return recordText(blocks, speakerName);
  })();

  /** The file of the chosen format: Word and PDF are made on demand, the others are the preview. */
  const makeFile = async (): Promise<Blob> => {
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
    if (await copyToClipboard(preview)) toast.success(t('transcriptionCopied'));
    else toast.error(t('transcriptionCopyFailed'));
  };

  const choice = (id: DocumentId, icon: React.ReactNode, name: string, description: string) => (
    <Item asChild variant={document === id ? 'highlight' : 'outline'}>
      {/* eslint-disable-next-line design-system/no-raw-ui-elements -- the DS Item as a button (its `asChild`) */}
      <button type="button" aria-pressed={document === id} onClick={() => setDocument(id)}>
        <ItemMedia>
          <IconTile tone={document === id ? 'primary' : 'neutral'} size="md">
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
  return (
    <Grid cols="aside" gap="lg">
      <Card>
        <div className="flex flex-col gap-stack-md p-6">
          <PanelSection title={t('transcriptionExportChoose')}>
            <div className="flex flex-col gap-stack-sm">
              <h3 className="m-0 text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
                {t('transcriptionExportDocuments')}
              </h3>
              {/* The AI summary needs the server: shown, not offered. */}
              <Item variant="outline" aria-disabled="true" className="opacity-60">
                <ItemMedia>
                  <IconTile tone="neutral" size="md">
                    <Sparkles aria-hidden="true" />
                  </IconTile>
                </ItemMedia>
                <ItemContent>
                  <ItemTitle>{t('transcriptionExportSummary')}</ItemTitle>
                  <ItemDescription>{t('transcriptionExportSummaryUnavailable')}</ItemDescription>
                </ItemContent>
              </Item>
              {choice('full', <MessageSquareText aria-hidden="true" />, t('transcriptionExportFull'), t('transcriptionExportFullHint'))}
              <h3 className="m-0 mt-2 text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
                {t('transcriptionExportVideo')}
              </h3>
              {choice('subtitles', <Captions aria-hidden="true" />, t('transcriptionExportSubtitles'), t('transcriptionExportSubtitlesHint'))}
              <h3 className="m-0 mt-2 text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
                {t('transcriptionExportData')}
              </h3>
              {choice('raw', <Braces aria-hidden="true" />, t('transcriptionExportRaw'), t('transcriptionExportRawHint'))}
            </div>
          </PanelSection>
        </div>
      </Card>
      <Card className="overflow-hidden">
        <div className="border-b border-outline-variant px-6 py-4 text-xs font-semibold uppercase tracking-wider text-on-surface">
          {t('transcriptionExportPreview')}
        </div>
        <pre
          // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrolling region must take the keyboard focus to be scrolled by it
          tabIndex={0}
          aria-label={t('transcriptionExportPreview')}
          className="m-0 max-h-[50vh] overflow-auto whitespace-pre-wrap break-words p-6 font-mono text-sm text-on-surface"
        >
          {preview}
        </pre>
        <div className="flex flex-col gap-3 border-t border-outline-variant bg-surface-container px-6 py-4">
          <span className="text-xs font-semibold uppercase tracking-wider text-on-surface-variant">
            {t('transcriptionExportDownloadAs')}
          </span>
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
      </Card>
    </Grid>
  );
}
