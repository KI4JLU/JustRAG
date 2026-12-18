import { useEffect, useMemo, useRef, useState } from 'react';
import { ArrowLeft, Download, TriangleAlert } from 'lucide-react';
import {
  Alert,
  AlertAction,
  AlertDescription,
  Badge,
  Button,
  Card,
  SegmentedControl,
  Skeleton,
  Spinner,
  WaveformPlayer,
  type WaveformPlayerHandle,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { useReducedMotion } from '../../hooks/useReducedMotion';
import { copyToClipboard } from '../../utils/clipboard';
import { ExportPanel } from './ExportPanel';
import { downloadTextFile, textFileName, transcriptText } from './exportText';
import { blockAt, blockElementId, buildBlocks, speakerColor, type SpeakerBlock } from './blocks';
import { TranscriptBlocks } from './TranscriptBlocks';
import type { Segment, TranscriptionApi } from './types';
import { usePlayerLabels } from './usePlayerLabels';
import { useSummary } from './useSummary';
import { useTranscriptionResult } from './useTranscriptionResult';

export interface ResultViewProps {
  api: TranscriptionApi;
  jobId: string;
  /** Back to the queue. */
  onBack: () => void;
}

/**
 * One completed transcription, read only: the audio as a waveform whose bars are coloured by who
 * speaks, and the text as speaker blocks. The player and the blocks follow each other: a block
 * plays from its dot or time, and the block being played is marked and scrolled into view.
 */
export function ResultView({ api, jobId, onBack }: ResultViewProps) {
  const { t } = useTheme();
  const [attempt, setAttempt] = useState(0);
  const state = useTranscriptionResult(api, jobId, attempt);

  const back = (
    <Button type="button" variant="ghost" className="self-start" onClick={onBack}>
      <ArrowLeft aria-hidden="true" className="size-4" />
      {t('transcriptionResultBack')}
    </Button>
  );

  if (state.status === 'loading') {
    return (
      <div className="flex flex-col gap-stack-lg">
        {back}
        <Spinner label={t('loading')} className="self-center" />
        <Skeleton className="h-24 w-full" />
      </div>
    );
  }
  if (state.status === 'notReady' || state.status === 'notFound' || state.status === 'error') {
    const key =
      state.status === 'notReady'
        ? 'transcriptionResultNotReady'
        : state.status === 'notFound'
          ? 'transcriptionResultNotFound'
          : 'transcriptionResultFailed';
    return (
      <div className="flex flex-col gap-stack-lg">
        {back}
        <Alert tone="warning" icon={<TriangleAlert />}>
          <AlertDescription>{t(key)}</AlertDescription>
          {state.status === 'error' && (
            <AlertAction>
              <Button type="button" variant="outline" size="sm" onClick={() => setAttempt((n) => n + 1)}>
                {t('transcriptionResultReload')}
              </Button>
            </AlertAction>
          )}
        </Alert>
      </div>
    );
  }

  return (
    <ReadyResult
      api={api}
      jobId={jobId}
      back={back}
      filename={state.job.filename}
      language={state.result.language}
      duration={state.job.duration}
      segments={state.result.segments}
      audio={state.audio.status === 'ready' ? state.audio.blob : null}
      audioFailed={state.audio.status === 'failed'}
    />
  );
}

interface ReadyResultProps {
  api: TranscriptionApi;
  jobId: string;
  back: React.ReactNode;
  filename: string;
  language: string | null;
  duration: number | null;
  segments: readonly Segment[];
  audio: Blob | null;
  audioFailed: boolean;
}

function ReadyResult({ api, jobId, back, filename, language, duration, segments, audio, audioFailed }: ReadyResultProps) {
  const { t } = useTheme();
  const toast = useToast();
  const reducedMotion = useReducedMotion();
  const player = useRef<WaveformPlayerHandle>(null);
  const [time, setTime] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [tab, setTab] = useState<'preview' | 'export'>('preview');
  const blocks = useMemo(() => buildBlocks(segments), [segments]);
  // Kept here, not in the Export tab, so a summary stays when the tab changes.
  const summary = useSummary(api, jobId);
  const activeBlock = blockAt(blocks, time);

  const speakerName = (block: SpeakerBlock): string =>
    block.speaker ?? t('transcriptionUnknownSpeaker').replace('{n}', String(block.unknown ?? ''));

  // The player's bars in the colour of who speaks.
  const stretches = useMemo(
    () =>
      blocks.map((block) => ({
        start: block.start,
        end: block.end,
        color: speakerColor(block.speakerIndex),
        label: block.speaker ?? t('transcriptionUnknownSpeaker').replace('{n}', String(block.unknown ?? '')),
      })),
    [blocks, t],
  );

  const labels = usePlayerLabels();

  // While it plays, the block being played stays in view.
  useEffect(() => {
    if (!playing || activeBlock < 0) return;
    document
      .getElementById(blockElementId(activeBlock))
      ?.scrollIntoView({ block: 'nearest', behavior: reducedMotion ? 'auto' : 'smooth' });
  }, [playing, activeBlock, reducedMotion]);

  const saveText = (): void => downloadTextFile(textFileName(filename), transcriptText(blocks, speakerName));

  const copy = async (block: SpeakerBlock): Promise<void> => {
    const ok = await copyToClipboard(`${speakerName(block)}: ${block.text}`);
    if (ok) toast.success(t('transcriptionCopied'));
    else toast.error(t('transcriptionCopyFailed'));
  };

  return (
    <div className="flex flex-col gap-stack-lg">
      {back}
      <header className="flex flex-wrap items-center gap-3">
        <h2 className="m-0 min-w-0 break-all font-headline-md text-headline-md-mobile text-on-surface md:text-headline-md">
          {filename}
        </h2>
        {language ? <Badge tone="neutral">{language.toUpperCase()}</Badge> : null}
        <Button type="button" variant="outline" className="ml-auto" disabled={blocks.length === 0} onClick={saveText}>
          <Download aria-hidden="true" className="size-4" />
          {t('transcriptionSaveText')}
        </Button>
      </header>
      <SegmentedControl
        variant="solid"
        aria-label={t('transcriptionTabs')}
        options={[
          { value: 'preview', label: t('transcriptionTabPreview') },
          { value: 'export', label: t('transcriptionTabExport') },
        ]}
        value={tab}
        onValueChange={(next) => setTab(next === 'export' ? 'export' : 'preview')}
        className="self-center"
      />
      {/* The preview stays mounted while the other tab shows, so the audio is not cut off. */}
      <div hidden={tab !== 'preview'}>
        {/* One card, as in HAWKI: its title, the player as a band under it, the text scrolling within. */}
        <Card className="overflow-hidden">
          <div className="border-b border-outline-variant px-6 py-4 text-xs font-semibold uppercase tracking-wider text-on-surface">
            {t('transcriptionResultCardTitle')}
          </div>
          <div className="flex flex-col gap-stack-sm border-b border-outline-variant bg-surface-container px-6 py-3">
            <WaveformPlayer
              ref={player}
              source={audio}
              name={filename}
              knownDuration={duration ?? undefined}
              stretches={stretches}
              labels={labels}
              onTimeUpdate={setTime}
              onPlayingChange={setPlaying}
            />
            {audioFailed && (
              <Alert tone="warning" icon={<TriangleAlert />}>
                <AlertDescription>{t('transcriptionAudioFailed')}</AlertDescription>
              </Alert>
            )}
          </div>
          <div className="max-h-[70vh] overflow-y-auto p-4">
            {blocks.length === 0 ? (
              <Alert tone="info">
                <AlertDescription>{t('transcriptionResultEmpty')}</AlertDescription>
              </Alert>
            ) : (
              <TranscriptBlocks
                blocks={blocks}
                activeBlock={activeBlock}
                playing={playing}
                hasAudio={audio !== null}
                speakerName={speakerName}
                onPlay={(block) => {
                  player.current?.seek(block.start);
                  void player.current?.play();
                }}
                onPause={() => player.current?.pause()}
                onSeek={(block) => player.current?.seek(block.start)}
                onCopy={(block) => void copy(block)}
              />
            )}
          </div>
        </Card>
      </div>
      {tab === 'export' && (
        <ExportPanel
          filename={filename}
          language={language}
          duration={duration}
          segments={segments}
          blocks={blocks}
          speakerName={speakerName}
          summary={summary}
        />
      )}
    </div>
  );
}
