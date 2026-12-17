import { useCallback, useMemo } from 'react';
import { TabsContent } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useAppNav } from '../../contexts/AppNavContext';
import { buildBlocks, speakerColor, type SpeakerBlock } from './blocks';
import { ExportPanel } from './ExportPanel';
import { SAMPLE_DURATION, SAMPLE_LANGUAGE, SAMPLE_NAME, SAMPLE_SEGMENTS } from './sampleTranscript';
import type { TranscriptionApi } from './types';
import { useSummary } from './useSummary';
import { useTranscriptFormat } from './useTranscriptFormat';

/**
 * The Export tab before the user has a transcript of their own (the Atlas proposal): every document on
 * the example transcript, the templates to choose and edit — they are the user's and apply to every
 * later transcript —, and no download. „Audio hinzufügen" leads back to the recording page.
 */
export function SampleExport({ api }: { api: TranscriptionApi }) {
  const { t } = useTheme();
  const { onViewTranscription } = useAppNav();
  const blocks = useMemo(() => buildBlocks(SAMPLE_SEGMENTS), []);
  // The templates as on a real transcript; there is none to summarise (`null`).
  const summary = useSummary(api, null);
  const formatting = useTranscriptFormat(api);
  const colorOf = useCallback((block: SpeakerBlock): string => speakerColor(block.speakerIndex), []);
  const speakerName = useCallback(
    (block: SpeakerBlock): string => block.speaker ?? t('transcriptionUnknownSpeaker').replace('{n}', String(block.unknown ?? '')),
    [t],
  );

  return (
    <TabsContent value="export">
      <ExportPanel
        sample
        onAddAudio={onViewTranscription}
        filename={SAMPLE_NAME}
        language={SAMPLE_LANGUAGE}
        duration={SAMPLE_DURATION}
        segments={SAMPLE_SEGMENTS}
        blocks={blocks}
        speakerName={speakerName}
        colorOf={colorOf}
        summary={summary}
        formatting={formatting}
      />
    </TabsContent>
  );
}
