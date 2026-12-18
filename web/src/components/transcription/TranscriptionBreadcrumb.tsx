import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useTranscriptionHistory } from './transcriptionHistory';

export interface TranscriptionBreadcrumbProps {
  /** The transcript that is open. */
  transcriptId: string;
  /** Back to the queue page. */
  onViewTranscription?: () => void;
}

/**
 * The frame bar's page label on a result, as a topic has it („Mein Wissen / Thema 1"):
 * „Transkription / Transkript 1". The first step is a real link to the queue's URL (it opens in a new
 * tab), a plain click stays in the app. The transcript's name comes from the finished transcripts the
 * sidebar lists; until they are read the bar says only „Transkription". Not a heading: the bar is
 * chrome.
 */
export function TranscriptionBreadcrumb({ transcriptId, onViewTranscription }: TranscriptionBreadcrumbProps) {
  const { t } = useTheme();
  const { state } = useTranscriptionHistory();
  const transcript = state.transcripts.find((one) => one.id === transcriptId);
  return (
    <Breadcrumb aria-label={t('breadcrumbNav')} className="min-w-0">
      <BreadcrumbList className="flex-nowrap">
        <BreadcrumbItem className="shrink-0">
          <BreadcrumbLink
            href="/transcription"
            onClick={(event) => {
              if (!onViewTranscription || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
              event.preventDefault();
              onViewTranscription();
            }}
          >
            {t('transcriptionTitle')}
          </BreadcrumbLink>
        </BreadcrumbItem>
        {transcript && (
          <>
            <BreadcrumbSeparator>/</BreadcrumbSeparator>
            <BreadcrumbItem className="min-w-0">
              <BreadcrumbPage className="truncate">{transcript.name}</BreadcrumbPage>
            </BreadcrumbItem>
          </>
        )}
      </BreadcrumbList>
    </Breadcrumb>
  );
}
