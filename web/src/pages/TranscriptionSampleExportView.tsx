import { useEffect } from 'react';
import { Alert, AlertDescription, Container, PageHeader } from '@ki4jlu/design-system';
import { TriangleAlert } from 'lucide-react';
import { useTheme } from '../contexts/ThemeContext';
import { useAppNav } from '../contexts/AppNavContext';
import { AppChrome } from '../components/shell/AppChrome';
import { defaultTranscriptionApi } from '../components/transcription/defaultApi';
import { ResultSkeleton } from '../components/transcription/TranscriptionSkeletons';
import { SampleExport } from '../components/transcription/SampleExport';
import { TranscriptionTabs } from '../components/transcription/TranscriptionTabs';
import { useTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { useTranscriptionHistory, useTranscriptionHistorySource } from '../components/transcription/transcriptionHistory';
import type { TranscriptionApi } from '../components/transcription/types';

/** Anchors the skip link; must match the `contentId` handed to `AppChrome`. */
const CONTENT_ID = 'transcription-content';

export interface TranscriptionSampleExportViewProps {
  /** What the page talks to; the transcription's routes while left out (tests, stories). */
  api?: TranscriptionApi;
}

/**
 * „Export" before there is a transcript, on `/transcription/export`: the tab shows what can be exported
 * on an example (the Atlas proposal) instead of being disabled. Once „Verlauf" has a transcript, the
 * URL opens the newest one's export, as the tab does.
 */
export function TranscriptionSampleExportView({ api = defaultTranscriptionApi }: TranscriptionSampleExportViewProps) {
  const { t } = useTheme();
  const { onOpenTranscriptionResult } = useAppNav();
  const { status, config } = useTranscriptionConfig(api);
  useTranscriptionHistorySource(api);
  const { state: history } = useTranscriptionHistory();
  const newest = history.status === 'ready' ? (history.transcripts[0] ?? null) : null;

  // A transcript of the user's exists: its export, not the example („Du hast noch keine Audiodatei" would be untrue).
  useEffect(() => {
    if (newest) onOpenTranscriptionResult?.(newest.id, 'export', { replace: true });
  }, [newest, onOpenTranscriptionResult]);

  return (
    <AppChrome active="transcription" contentId={CONTENT_ID}>
      <section id={CONTENT_ID} aria-label={t('transcriptionTitle')} className="flex flex-col">
        <Container size="page" className="flex flex-col gap-stack-lg py-gutter md:py-margin-page">
          <PageHeader title={t('transcriptionTitle')} description={t('transcriptionExportDescription')} />
          {status === 'idle' || status === 'loading' || newest ? (
            <ResultSkeleton />
          ) : config === null ? (
            <Alert tone="warning" icon={<TriangleAlert />}>
              <AlertDescription>{t('transcriptionUnavailable')}</AlertDescription>
            </Alert>
          ) : !config.enabled ? (
            <Alert tone="warning" icon={<TriangleAlert />}>
              <AlertDescription>{t('transcriptionDisabled')}</AlertDescription>
            </Alert>
          ) : (
            <TranscriptionTabs value="export" transcriptId={null}>
              <SampleExport api={api} />
            </TranscriptionTabs>
          )}
        </Container>
      </section>
    </AppChrome>
  );
}
