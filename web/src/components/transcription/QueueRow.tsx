import { useState } from 'react';
import { FileAudio, FileText, RotateCcw, X } from 'lucide-react';
import {
  Badge,
  Button,
  IconTile,
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemMedia,
  ItemTitle,
  Progress,
  WaveformPlayer,
  formatTime,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { userErrorMessage } from '../../utils/userErrors';
import type { ItemPhase, QueueItem } from './queueStore';
import { usePlayerLabels } from './usePlayerLabels';
import { formatBytes } from './validation';

const PHASE_KEYS: Record<ItemPhase, string> = {
  ready: 'transcriptionPhaseReady',
  waiting: 'transcriptionPhaseWaiting',
  creating: 'transcriptionPhaseCreating',
  uploading: 'transcriptionPhaseUploading',
  queued: 'transcriptionPhaseQueued',
  transcribing: 'transcriptionPhaseTranscribing',
  completed: 'transcriptionPhaseCompleted',
  failed: 'transcriptionPhaseFailed',
};

type Tone = 'neutral' | 'info' | 'success' | 'error';

const PHASE_TONES: Record<ItemPhase, Tone> = {
  ready: 'neutral',
  waiting: 'neutral',
  creating: 'info',
  uploading: 'info',
  queued: 'info',
  transcribing: 'info',
  completed: 'success',
  failed: 'error',
};

/** The phases with a bar: the file is on its way to the server or being worked on there. */
const BAR_PHASES: readonly ItemPhase[] = ['creating', 'uploading', 'queued', 'transcribing'];

/**
 * The largest file a row decodes for its waveform: every row in the list does it, so the limit is
 * lower than the player's own. A larger file shows placeholder bars and plays all the same.
 */
const PREVIEW_MAX_DECODE_BYTES = 50 * 1024 * 1024;

export interface QueueRowProps {
  item: QueueItem;
  onRetry: (item: QueueItem) => void;
  onRemove: (item: QueueItem) => void;
  /** Opens a completed file's result; without it the row has no such action. */
  onOpenResult?: (item: QueueItem) => void;
}

/**
 * One file of the queue: its name and size, the phase it is in, the bar while it is on its way, the
 * reason when it failed, and the actions: try again (only where the browser still has the bytes)
 * and remove.
 */
export function QueueRow({ item, onRetry, onRemove, onOpenResult }: QueueRowProps) {
  const { t, language } = useTheme();
  const playerLabels = usePlayerLabels();
  /** The recording's length, once the browser read it from the file. */
  const [length, setLength] = useState<number | null>(null);
  const tone = PHASE_TONES[item.phase];
  const canRetry = item.phase === 'failed' && item.file !== null;
  const canOpen = item.phase === 'completed' && item.jobId !== null && onOpenResult !== undefined;

  const reason =
    item.error === null
      ? null
      : item.error.code === 'upload_interrupted'
        ? t('transcriptionUploadInterrupted')
        : userErrorMessage(item.error, t, { name: item.name, fallbackKey: 'transcriptionFailed', locale: language });

  return (
    <Item role="listitem" size="sm" variant="outline">
      <ItemMedia>
        <IconTile tone={tone} size="md">
          <FileAudio aria-hidden="true" />
        </IconTile>
      </ItemMedia>
      <ItemContent>
        <ItemTitle className="w-full flex-wrap">
          <span className="min-w-0 break-all">{item.name}</span>
          <Badge tone={tone}>{t(PHASE_KEYS[item.phase])}</Badge>
        </ItemTitle>
        <ItemDescription>
          {[formatBytes(item.size), length !== null ? formatTime(length) : null].filter(Boolean).join(' · ')}
        </ItemDescription>
        {reason !== null && <ItemDescription className="text-error">{reason}</ItemDescription>}
        {/* The file can be listened to before it is started, and while it is on its way. */}
        {item.file !== null && (
          <WaveformPlayer
            source={item.file}
            name={item.name}
            size={item.size}
            compact
            labels={playerLabels}
            maxDecodeBytes={PREVIEW_MAX_DECODE_BYTES}
            onDuration={setLength}
          />
        )}
        {BAR_PHASES.includes(item.phase) && (
          <Progress
            value={item.progress}
            aria-label={t('transcriptionProgressNamed').replace('{name}', item.name)}
          />
        )}
      </ItemContent>
      <ItemActions>
        {canOpen && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            // The name starts with the visible text, and says which file's result it is.
            aria-label={t('transcriptionOpenResultNamed').replace('{name}', item.name)}
            onClick={() => onOpenResult?.(item)}
          >
            <FileText aria-hidden="true" className="size-4" />
            {t('transcriptionOpenResult')}
          </Button>
        )}
        {canRetry && (
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t('transcriptionRetryNamed').replace('{name}', item.name)}
            onClick={() => onRetry(item)}
          >
            <RotateCcw aria-hidden="true" className="size-4" />
          </Button>
        )}
        <Button
          type="button"
          variant="ghost"
          size="icon"
          aria-label={t('transcriptionRemoveNamed').replace('{name}', item.name)}
          onClick={() => onRemove(item)}
        >
          <X aria-hidden="true" className="size-4" />
        </Button>
      </ItemActions>
    </Item>
  );
}
