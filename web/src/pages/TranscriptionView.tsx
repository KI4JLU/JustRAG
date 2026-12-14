import {
  Alert,
  AlertDescription,
  Container,
  PageHeader,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@ki4jlu/design-system';
import { ExternalLink, Eye, Mic, PenLine, TriangleAlert } from 'lucide-react';
import { useTheme } from '../contexts/ThemeContext';
import { AppChrome } from '../components/shell/AppChrome';
import { defaultTranscriptionApi } from '../components/transcription/defaultApi';
import { UploadSkeleton } from '../components/transcription/TranscriptionSkeletons';
import { useTranscriptionConfig } from '../components/transcription/transcriptionConfig';
import { useTranscriptionHistorySource } from '../components/transcription/transcriptionHistory';
import type { TranscriptionApi } from '../components/transcription/types';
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
            // The four views of a transcription (Atlas proposal). DS Tabs: each tab names its own region
            // of content; `segmented` is the track with the raised active tab. Only „Aufnahme" exists
            // on this page: the others need an open transcript and stay disabled until there is one.
            <Tabs value="aufnahme">
              <TabsList variant="segmented" aria-label={t('transcriptionViews')} className="self-start">
                <TabsTrigger value="aufnahme">
                  <Mic aria-hidden="true" className="size-4" />
                  {t('transcriptionViewRecord')}
                </TabsTrigger>
                <TabsTrigger value="bearbeiten" disabled>
                  <PenLine aria-hidden="true" className="size-4" />
                  {t('transcriptionViewEdit')}
                </TabsTrigger>
                <TabsTrigger value="vorschau" disabled>
                  <Eye aria-hidden="true" className="size-4" />
                  {t('transcriptionViewPreview')}
                </TabsTrigger>
                <TabsTrigger value="export" disabled>
                  <ExternalLink aria-hidden="true" className="size-4" />
                  {t('transcriptionViewExport')}
                </TabsTrigger>
              </TabsList>
              <TabsContent value="aufnahme">
                <UploadWorkspace config={config} api={api} />
              </TabsContent>
            </Tabs>
          )}
        </Container>
      </section>
    </AppChrome>
  );
}
