import type { ReactNode } from 'react';
import { ExternalLink, Eye, Mic, PenLine } from 'lucide-react';
import { Tabs, TabsList, TabsTrigger } from '@ki4jlu/design-system';
import { useAppNav } from '../../contexts/AppNavContext';
import { useTheme } from '../../contexts/ThemeContext';
import type { TranscriptionTab } from '../../routing/navigation';
import { markTranscriptRead, useTranscriptionHistory } from './transcriptionHistory';

/** The four views of a transcription (Atlas proposal): the recording page, then a transcript's three. */
export type TranscriptionViewId = 'record' | TranscriptionTab;

export interface TranscriptionTabsProps {
  /** The view on screen; it comes from the URL. */
  value: TranscriptionViewId;
  /** The open transcript; `null` on the recording page. */
  transcriptId: string | null;
  /** The panels (`TabsContent`) of the views this page shows. */
  children: ReactNode;
}

/**
 * The views of a transcription as DS Tabs (each tab names its region), shared by the recording page and
 * a transcript's page. Every view is its own URL, so a tab navigates: „Aufnahme" to `/transcription`,
 * the others to the open transcript's view. Without an open transcript, „Vorschau" and „Export" open
 * the newest one of „Verlauf" (as the Atlas proposal does). While there is none, „Vorschau" is disabled
 * and „Export" opens the export on an example (`/transcription/export`), so what it can do is seen
 * before the first file. „Bearbeiten" stays disabled until the editor exists.
 */
export function TranscriptionTabs({ value, transcriptId, children }: TranscriptionTabsProps) {
  const { t } = useTheme();
  const { onViewTranscription, onOpenTranscriptionResult, onViewTranscriptionExport } = useAppNav();
  const { state } = useTranscriptionHistory();
  // „Verlauf" lists the newest first.
  const newest = state.transcripts[0] ?? null;
  const target = transcriptId ?? newest?.id ?? null;

  const open = (next: string): void => {
    if (next === value) return;
    if (next === 'record') {
      onViewTranscription?.();
      return;
    }
    if (target === null) {
      // No transcript yet: „Export" shows what it can do on an example.
      if (next === 'export') onViewTranscriptionExport?.();
      return;
    }
    // Opened from here, not from its row: it is read now, as the row's own click does.
    if (transcriptId === null && newest?.unread) markTranscriptRead(newest.id);
    onOpenTranscriptionResult?.(target, next as TranscriptionTab);
  };

  return (
    // Manual activation: an arrow key moves the focus only, Enter opens the view (a view is a navigation).
    <Tabs value={value} onValueChange={open} activationMode="manual">
      <TabsList variant="segmented" aria-label={t('transcriptionViews')} className="self-start">
        <TabsTrigger value="record">
          <Mic aria-hidden="true" className="size-4" />
          {t('transcriptionViewRecord')}
        </TabsTrigger>
        <TabsTrigger value="edit" disabled>
          <PenLine aria-hidden="true" className="size-4" />
          {t('transcriptionViewEdit')}
        </TabsTrigger>
        <TabsTrigger value="preview" disabled={target === null}>
          <Eye aria-hidden="true" className="size-4" />
          {t('transcriptionViewPreview')}
        </TabsTrigger>
        <TabsTrigger value="export">
          <ExternalLink aria-hidden="true" className="size-4" />
          {t('transcriptionViewExport')}
        </TabsTrigger>
      </TabsList>
      {children}
    </Tabs>
  );
}
