import { Alert, AlertDescription, Container } from '@ki4jlu/design-system';
import { TriangleAlert } from 'lucide-react';
import { useTheme } from '../contexts/ThemeContext';
import { AppChrome } from '../components/shell/AppChrome';
import { defaultTranscriptionApi } from '../components/transcription/defaultApi';
import { ResultView } from '../components/transcription/ResultView';
import { ResultSkeleton } from '../components/transcription/TranscriptionSkeletons';
import { TranscriptionTabs } from '../components/transcription/TranscriptionTabs';
import { useTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { useTranscriptionHistorySource } from '../components/transcription/transcriptionHistory';
import type { TranscriptionApi } from '../components/transcription/types';

/** Anchors the skip link; must match the `contentId` handed to `AppChrome`. */
const CONTENT_ID = 'transcription-content';

export interface TranscriptionResultViewProps {
  /** The transcript (a group of files) to show. */
  transcriptId: string;
  /** Its view, from the URL: the preview, or the export with the summary. */
  tab?: 'preview' | 'export';
  /** What the page talks to; the transcription's routes while left out (tests, stories). */
  api?: TranscriptionApi;
}

/**
 * „Transkription", one result: the joined text of a finished transcript (all files of a group) with
 * their audio, on the URL `/transcription/<transcript>`. Shown only while the extension is switched on, like the queue.
 */
export function TranscriptionResultView({ transcriptId, tab = 'preview', api = defaultTranscriptionApi }: TranscriptionResultViewProps) {
  const { t } = useTheme();
  const { status, config } = useTranscriptionConfig(api);
  useTranscriptionHistorySource(api);

  return (
    <AppChrome active="transcription" contentId={CONTENT_ID}>
      <section id={CONTENT_ID} aria-label={t('transcriptionTitle')} className="flex flex-col">
        <Container size="page" className="flex flex-col gap-stack-lg py-gutter md:py-margin-page">
          {/* The frame's bar is the visible header („Transkription / <file>"); the page keeps its heading for the outline. */}
          <h1 className="sr-only">{t('transcriptionTitle')}</h1>
          {status === 'idle' || status === 'loading' ? (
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
            // The same four views as on the recording page; this page shows a transcript's preview and export.
            <TranscriptionTabs value={tab} transcriptId={transcriptId}>
              <ResultView api={api} transcriptId={transcriptId} tab={tab} />
            </TranscriptionTabs>
          )}
        </Container>
      </section>
    </AppChrome>
  );
}
