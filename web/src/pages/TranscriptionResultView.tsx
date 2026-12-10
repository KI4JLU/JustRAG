import { Alert, AlertDescription, Container, PageHeader, Spinner } from '@ki4jlu/design-system';
import { TriangleAlert } from 'lucide-react';
import { useAppNav } from '../contexts/AppNavContext';
import { useTheme } from '../contexts/ThemeContext';
import { AppChrome } from '../components/shell/AppChrome';
import { defaultTranscriptionApi } from '../components/transcription/defaultApi';
import { ResultView } from '../components/transcription/ResultView';
import { useTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import type { TranscriptionApi } from '../components/transcription/types';

/** Anchors the skip link; must match the `contentId` handed to `AppChrome`. */
const CONTENT_ID = 'transcription-content';

export interface TranscriptionResultViewProps {
  jobId: string;
  /** What the page talks to; the transcription's routes while left out (tests, stories). */
  api?: TranscriptionApi;
}

/**
 * „Transkription", one result: the text of a completed transcription with its audio, on the URL
 * `/transcription/<job>`. Shown only while the extension is switched on, like the queue.
 */
export function TranscriptionResultView({ jobId, api = defaultTranscriptionApi }: TranscriptionResultViewProps) {
  const { t } = useTheme();
  const { onViewTranscription } = useAppNav();
  const { status, config } = useTranscriptionConfig(api);

  return (
    <AppChrome active="transcription" contentId={CONTENT_ID}>
      <section id={CONTENT_ID} aria-label={t('transcriptionTitle')} className="flex flex-col">
        <Container size="page" className="flex flex-col gap-stack-lg py-gutter md:py-margin-page">
          <PageHeader title={t('transcriptionTitle')} />
          {status === 'idle' || status === 'loading' ? (
            <Spinner label={t('loading')} className="self-center" />
          ) : config === null ? (
            <Alert tone="warning" icon={<TriangleAlert />}>
              <AlertDescription>{t('transcriptionUnavailable')}</AlertDescription>
            </Alert>
          ) : !config.enabled ? (
            <Alert tone="warning" icon={<TriangleAlert />}>
              <AlertDescription>{t('transcriptionDisabled')}</AlertDescription>
            </Alert>
          ) : (
            <ResultView api={api} jobId={jobId} onBack={() => onViewTranscription?.()} />
          )}
        </Container>
      </section>
    </AppChrome>
  );
}
