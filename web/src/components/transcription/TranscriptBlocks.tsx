import { Pause } from 'lucide-react';
import { Button, CopyButton } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import { blockElementId, formatTimestamp, type SpeakerBlock } from './blocks';

export interface TranscriptBlocksProps {
  blocks: readonly SpeakerBlock[];
  /** The block the player is in, or -1. */
  activeBlock: number;
  playing: boolean;
  /** Without audio the blocks only show text: no playing, no jumping. */
  hasAudio: boolean;
  speakerName: (block: SpeakerBlock) => string;
  /** The speaker's colour, as a CSS colour (`speakerColor`). */
  colorOf: (block: SpeakerBlock) => string;
  onPlay: (block: SpeakerBlock) => void;
  onPause: () => void;
  onSeek: (block: SpeakerBlock) => void;
}

/**
 * The transcript as speaker blocks, as in HAWKI's preview: a round avatar in the speaker's colour
 * that plays the block, the speaker's name and the time it starts (which jumps the player there),
 * and the text below. A block can be copied. The block the player is in is marked (`aria-current`)
 * and tinted.
 */
export function TranscriptBlocks({
  blocks,
  activeBlock,
  playing,
  hasAudio,
  speakerName,
  colorOf,
  onPlay,
  onPause,
  onSeek,
}: TranscriptBlocksProps) {
  const { t } = useTheme();
  const toast = useToast();
  return (
    <ol aria-label={t('transcriptionTranscriptLabel')} className="m-0 flex list-none flex-col gap-stack-md p-0">
      {blocks.map((block) => {
        const name = speakerName(block);
        const active = activeBlock === block.index;
        const isPlaying = playing && active;
        const time = formatTimestamp(block.start);
        return (
          <li
            key={block.index}
            id={blockElementId(block.index)}
            aria-current={active ? 'true' : undefined}
            className={`flex gap-4 rounded-xl p-3 transition-colors ${active ? 'bg-primary/10' : ''}`}
          >
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="size-10 shrink-0 rounded-full"
              style={{ backgroundColor: colorOf(block) }}
              disabled={!hasAudio}
              aria-label={
                isPlaying
                  ? t('transcriptionPauseBlock')
                  : t('transcriptionPlayBlock').replace('{time}', time).replace('{name}', name)
              }
              onClick={() => (isPlaying ? onPause() : onPlay(block))}
            >
              {isPlaying ? <Pause aria-hidden="true" className="size-4" /> : null}
            </Button>
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <div className="flex flex-wrap items-center gap-2 text-sm text-on-surface-variant">
                <span className="font-medium">{name}</span>
                <span aria-hidden="true">•</span>
                <Button
                  type="button"
                  variant="link"
                  size="sm"
                  disabled={!hasAudio}
                  aria-label={t('transcriptionSeekTo').replace('{time}', time)}
                  onClick={() => onSeek(block)}
                >
                  [{time}]
                </Button>
                <CopyButton
                  text={`${name}: ${block.text}`}
                  labels={{ copy: t('transcriptionCopyBlock').replace('{name}', name), copied: t('transcriptionCopied') }}
                  className="ml-auto"
                  onCopyError={() => toast.error(t('transcriptionCopyFailed'))}
                />
              </div>
              <p className="m-0 text-body-base text-on-surface">{block.text}</p>
            </div>
          </li>
        );
      })}
    </ol>
  );
}
