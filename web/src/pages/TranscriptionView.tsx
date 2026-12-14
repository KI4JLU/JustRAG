import { Alert, AlertDescription, Container, PageHeader, TabsContent } from '@ki4jlu/design-system';
import { TriangleAlert } from 'lucide-react';
import { useTheme } from '../contexts/ThemeContext';
import { AppChrome } from '../components/shell/AppChrome';
import { defaultTranscriptionApi } from '../components/transcription/defaultApi';
import { UploadSkeleton } from '../components/transcription/TranscriptionSkeletons';
import { useTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { useTranscriptionHistorySource } from '../components/transcription/transcriptionHistory';
import type { TranscriptionApi } from '../components/transcription/types';
import { TranscriptionTabs } from '../components/transcription/TranscriptionTabs';
import { UploadWorkspace } from '../components/transcription/UploadWorkspace';

/** Anchors the skip link; must match the `contentId` handed to `AppChrome`. */
const CONTENT_ID = 'transcription-content';

export interface TranscriptionViewProps {
  /** What the queue talks to; the transcription's routes while left out (tests, stories). */
  api?: TranscriptionApi;
}

/**
 * „Transkription": turn audio files into text. This is the upload queue (choose files, settings,
 * phase and progress of each); the result view comes next. Shown only while the extension is
 * switched on (`config.enabled`); a direct visit while it is off says so.
 */
export function TranscriptionView({ api = defaultTranscriptionApi }: TranscriptionViewProps) {
  const { t } = useTheme();
  const { status, config } = useTranscriptionConfig(api);
  useTranscriptionHistorySource(api);

  return (
    <AppChrome active="transcription" contentId={CONTENT_ID}>
      <section id={CONTENT_ID} aria-label={t('transcriptionTitle')} className="flex flex-col">
        <Container size="page" className="flex flex-col gap-stack-lg py-gutter md:py-margin-page">
          <PageHeader title={t('transcriptionTitle')} description={t('transcriptionDescription')} />
          {status === 'idle' || status === 'loading' ? (
            <UploadSkeleton />
          ) : config === null ? (
            <Alert tone="warning" icon={<TriangleAlert />}>
              <AlertDescription>{t('transcriptionUnavailable')}</AlertDescription>
            </Alert>
          ) : !config.enabled ? (
            <Alert tone="warning" icon={<TriangleAlert />}>
              <AlertDescription>{t('transcriptionDisabled')}</AlertDescription>
            </Alert>
          ) : (
            // The four views of a transcription; this page is „Aufnahme", the others open a transcript.
            <TranscriptionTabs value="record" transcriptId={null}>
              <TabsContent value="record">
                <UploadWorkspace config={config} api={api} />
              </TabsContent>
            </TranscriptionTabs>
          )}
        </Container>
      </section>
    </AppChrome>
  );
}
