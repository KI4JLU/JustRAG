import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { TriangleAlert } from 'lucide-react';
import {
  Alert,
  AlertAction,
  AlertDescription,
  Button,
  Card,
  CardStrip,
  Eyebrow,
  PageToolbar,
  SegmentedControl,
  WaveformPlaylist,
  type WaveformPlayerHandle,
  type WaveformPlaylistFile,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useReducedMotion } from '../../hooks/useReducedMotion';
import { ExportPanel } from './ExportPanel';
import { blockAt, blockElementId, buildBlocks, speakerColor, type SpeakerBlock } from './blocks';
import { TranscriptBlocks } from './TranscriptBlocks';
import { ResultSkeleton } from './TranscriptionSkeletons';
import type { Segment, TranscriptFile, TranscriptionApi } from './types';
import { usePlayerLabels } from './usePlayerLabels';
import { useSummary } from './useSummary';
import { useTranscriptionResult } from './useTranscriptionResult';

export interface ResultViewProps {
  api: TranscriptionApi;
  /** The transcript (a group of files) to show. */
  transcriptId: string;
}

/**
 * One finished transcript, read only: the text of all its files joined, ki-chat's „Transcript 1"; the
 * audio of all of them as one waveform (DS `WaveformPlaylist`) whose bars are coloured by who speaks,
 * and the text as speaker blocks, its times from the start of the first file. The player and the blocks follow each other: a block
 * plays from its dot or time, and the block being played is marked and scrolled into view.
 */
export function ResultView({ api, transcriptId }: ResultViewProps) {
  const { t } = useTheme();
  const [attempt, setAttempt] = useState(0);
  const state = useTranscriptionResult(api, transcriptId, attempt);

  if (state.status === 'loading') {
    return <ResultSkeleton />;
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
      transcriptId={transcriptId}
      name={state.transcript.name}
      language={state.result.language}
      files={state.transcript.files}
      segments={state.result.segments}
      speakerColors={state.result.speakerColors}
      audio={state.audio.status === 'ready' ? state.audio.blobs : null}
      audioFailed={state.audio.status === 'failed'}
    />
  );
}

interface ReadyResultProps {
  api: TranscriptionApi;
  transcriptId: string;
  /** The transcript's name („Transkript 1"): the outline's heading, the player's and the export's name. */
  name: string;
  language: string | null;
  /** Its files in their order, each with its length and where it starts. */
  files: readonly TranscriptFile[];
  segments: readonly Segment[];
  /** The colours picked for the speakers (speaker → palette key); the others have their default. */
  speakerColors?: Readonly<Record<string, string>>;
  /** Each file's audio, in the files' order; `null` while it loads or when it failed. */
  audio: readonly Blob[] | null;
  audioFailed: boolean;
}

function ReadyResult({ api, transcriptId, name, language, files, segments, speakerColors, audio, audioFailed }: ReadyResultProps) {
  const { t } = useTheme();
  const reducedMotion = useReducedMotion();
  const player = useRef<WaveformPlayerHandle>(null);
  const [time, setTime] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [tab, setTab] = useState<'preview' | 'export'>('preview');
  const blocks = useMemo(() => buildBlocks(segments), [segments]);
  // Kept here, not in the Export tab, so a summary stays when the tab changes.
  const summary = useSummary(api, transcriptId);
  // The transcript's length: its files' after each other.
  const duration = files.reduce((sum, file) => sum + file.duration, 0);
  // The files as the player plays them, one after the other on one time line.
  const playlist = useMemo<WaveformPlaylistFile[]>(
    () =>
      audio === null
        ? []
        : files.map((file, index) => ({ source: audio[index]!, name: file.filename, duration: file.duration, size: file.size })),
    [audio, files],
  );
  const activeBlock = blockAt(blocks, time);

  const speakerName = (block: SpeakerBlock): string =>
    block.speaker ?? t('transcriptionUnknownSpeaker').replace('{n}', String(block.unknown ?? ''));
  // The colour picked for a speaker (kept by the server), else its default by order of appearance.
  const colorOf = useCallback(
    (block: SpeakerBlock): string =>
      speakerColor(block.speakerIndex, block.speaker === null ? undefined : speakerColors?.[block.speaker]),
    [speakerColors],
  );

  // The player's bars in the colour of who speaks.
  const stretches = useMemo(
    () =>
      blocks.map((block) => ({
        start: block.start,
        end: block.end,
        color: colorOf(block),
        label: block.speaker ?? t('transcriptionUnknownSpeaker').replace('{n}', String(block.unknown ?? '')),
      })),
    [blocks, colorOf, t],
  );

  const labels = usePlayerLabels();

  // While it plays, the block being played stays in view.
  useEffect(() => {
    if (!playing || activeBlock < 0) return;
    document
      .getElementById(blockElementId(activeBlock))
      ?.scrollIntoView({ block: 'nearest', behavior: reducedMotion ? 'auto' : 'smooth' });
  }, [playing, activeBlock, reducedMotion]);


  return (
    <div className="flex flex-col gap-stack-lg">
      {/* The frame's bar shows „Transkription / <transcript>" (as a topic's); the outline keeps its name. */}
      <h2 className="sr-only">{name}</h2>
      {/* The page's controls go in the DS toolbar row, not beside the title. */}
      <PageToolbar
        actions={
          <SegmentedControl
            variant="solid"
            aria-label={t('transcriptionTabs')}
            options={[
              { value: 'preview', label: t('transcriptionTabPreview') },
              { value: 'export', label: t('transcriptionTabExport') },
            ]}
            value={tab}
            onValueChange={(next) => setTab(next === 'export' ? 'export' : 'preview')}
          />
        }
      />
      {/* The preview stays mounted while the other tab shows, so the audio is not cut off. */}
      <div hidden={tab !== 'preview'}>
        {/* One card, as in HAWKI: its title, the player as a band under it, the text scrolling within. */}
        <Card className="overflow-hidden">
          <CardStrip>
            <Eyebrow>{t('transcriptionResultCardTitle')}</Eyebrow>
          </CardStrip>
          <CardStrip tone="raised" size="sm" className="flex flex-col gap-stack-sm">
            <WaveformPlaylist
              ref={player}
              files={playlist}
              name={name}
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
          </CardStrip>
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
                colorOf={colorOf}
                onPlay={(block) => {
                  player.current?.seek(block.start);
                  void player.current?.play();
                }}
                onPause={() => player.current?.pause()}
                onSeek={(block) => player.current?.seek(block.start)}
              />
            )}
          </div>
        </Card>
      </div>
      {tab === 'export' && (
        <ExportPanel
          filename={name}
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
