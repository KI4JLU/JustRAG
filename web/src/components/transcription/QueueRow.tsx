import { forwardRef } from 'react';
import { RotateCcw, Users, X } from 'lucide-react';
import {
  CountBadge,
  IconAction,
  Progress,
  SortableItemHandle,
  WaveformPlayer,
  cn,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { userErrorMessage } from '../../utils/userErrors';
import type { ItemPhase, QueueItem } from './queueStore';
import { usePlayerLabels } from './usePlayerLabels';
import { formatBytes } from './validation';
import { recordedDuration } from './recordedDuration';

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

/** The phases with a moving bar: the file is on its way to the server or being worked on there. */
const BAR_PHASES: readonly ItemPhase[] = ['creating', 'uploading', 'queued', 'transcribing'];

/** The bar of a phase that does not move, and the colour of the word beside it. */
const STILL_BAR: Partial<Record<ItemPhase, string>> = {
  ready: 'bg-outline-variant',
  waiting: 'bg-outline-variant',
  completed: 'bg-success',
  failed: 'bg-error',
};

const LABEL_TONES: Record<ItemPhase, string> = {
  ready: 'text-on-surface-variant',
  waiting: 'text-on-surface-variant',
  creating: 'text-primary',
  uploading: 'text-primary',
  queued: 'text-primary',
  transcribing: 'text-primary',
  completed: 'text-success',
  failed: 'text-error',
};

/**
 * The largest file a row decodes for its waveform: every row in the list does it, so the limit is
 * lower than the player's own. A larger file shows placeholder bars and plays all the same.
 */
const PREVIEW_MAX_DECODE_BYTES = 50 * 1024 * 1024;

export interface QueueRowProps extends React.HTMLAttributes<HTMLDivElement> {
  item: QueueItem;
  onRetry: (item: QueueItem) => void;
  onRemove: (item: QueueItem) => void;
  /** Opens the dialog that names the voices of a file; without it the row has no such button. */
  onAdjustSpeakers?: (item: QueueItem) => void;
}

/**
 * One file of the queue, as a row of ki-chat's file list: the grip (a file that is not started yet
 * can be dragged to another place or transcript), the player with the file's name, size and
 * length, the waveform, the remove button, and under them a thin bar with the phase in capitals.
 * The reason when it failed, and the action try again (only where the browser still has the
 * bytes), stand beside the remove button; a finished file's result is opened from its transcript's
 * row (`UploadWorkspace`). It takes what a `SortableItem`
 * hands its child (`asChild`), so a ready row can be dragged.
 */
export const QueueRow = forwardRef<HTMLDivElement, QueueRowProps>(function QueueRow(
  { item, onRetry, onRemove, onAdjustSpeakers, className, ...rest },
  ref,
) {
  const { t, language } = useTheme();
  const playerLabels = usePlayerLabels();
  const canRetry = item.phase === 'failed' && item.file !== null;
  const stillBar = STILL_BAR[item.phase];
  // A file that is not started yet is analysed for its speakers; the word and the bar say so meanwhile.
  const analysing = item.phase === 'ready' && item.analysis === 'processing';
  const unnamed = item.voices.filter((voice) => voice.name === '').length;
  const canAdjust =
    onAdjustSpeakers !== undefined && item.phase === 'ready' && item.analysis === 'ready' && item.voices.length > 0;

  const reason =
    item.error === null
      ? null
      : item.error.code === 'upload_interrupted'
        ? t('transcriptionUploadInterrupted')
        : userErrorMessage(item.error, t, { name: item.name, fallbackKey: 'transcriptionFailed', locale: language });

  // A finished file has no buttons of its own: its transcript is opened, and deleted, from the transcript's row.
  const actions =
    item.phase === 'completed' ? null : (
      <div className="flex shrink-0 items-center gap-2">
        {canAdjust && (
          // The number over the icon is how many voices still have no name (the name of the button says it too).
          // Once the voices are saved the button turns green, as ki-chat's (`is-saved`), and its name says so.
          <CountBadge count={unnamed} tone="primary">
            <IconAction
              size="icon-sm"
              variant={item.voicesSaved ? 'success-outline' : 'outline'}
              label={
                t('transcriptionSpeakersAdjustNamed').replace('{name}', item.name) +
                (item.voicesSaved ? `, ${t('transcriptionSpeakersSaved')}` : '') +
                (unnamed > 0 ? `, ${t('transcriptionSpeakersUnnamed').replace('{n}', String(unnamed))}` : '')
              }
              onClick={() => onAdjustSpeakers?.(item)}
            >
              <Users aria-hidden="true" className="size-4" />
            </IconAction>
          </CountBadge>
        )}
        {canRetry && (
          <IconAction
            size="icon-sm"
            variant="outline"
            label={t('transcriptionRetryNamed').replace('{name}', item.name)}
            onClick={() => onRetry(item)}
          >
            <RotateCcw aria-hidden="true" className="size-4" />
          </IconAction>
        )}
        {/* An icon-only button names itself in a tooltip (DS IconAction), as the buttons beside it. */}
        <IconAction
          size="icon-sm"
          variant="ghost-destructive"
          label={t('transcriptionRemoveNamed').replace('{name}', item.name)}
          onClick={() => onRemove(item)}
        >
          <X aria-hidden="true" className="size-4" />
        </IconAction>
      </div>
    );

  return (
    <div
      ref={ref}
      role="listitem"
      {...rest}
      className={cn('flex items-center gap-3 border-b border-outline-variant px-5 py-3 last:border-b-0', className)}
    >
      {/* Only a file that is not started can be moved; outside a sortable list the grip renders nothing. */}
      {item.phase === 'ready' && (
        <SortableItemHandle
          vertical
          size="icon-sm"
          label={t('transcriptionMoveNamed').replace('{name}', item.name)}
          className="shrink-0 cursor-grab"
        />
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        {/* The file can be listened to before it is started, and while it is on its way. */}
        {item.file !== null ? (
          <WaveformPlayer
            source={item.file}
            name={item.name}
            size={item.size}
            // A recording names no length of its own; without it the player shows 00:00 and no waveform.
            knownDuration={recordedDuration(item.file)}
            labels={playerLabels}
            maxDecodeBytes={PREVIEW_MAX_DECODE_BYTES}
            density="dense"
            trailing={actions}
          />
        ) : (
          // A job restored from the server: its bytes are not in this browser, so there is no player.
          <div className="flex min-w-0 items-baseline gap-2">
            <span className="min-w-0 break-all text-sm font-bold text-on-surface">{item.name}</span>
            <span className="shrink-0 text-xs font-semibold text-on-surface-variant">{formatBytes(item.size)}</span>
            {actions && <span className="ml-auto">{actions}</span>}
          </div>
        )}
        <div className="flex items-center gap-3">
          {BAR_PHASES.includes(item.phase) ? (
            <Progress
              value={item.progress}
              aria-label={t('transcriptionProgressNamed').replace('{name}', item.name)}
              className="h-1 flex-1"
            />
          ) : (
            <div
              aria-hidden="true"
              className={cn('h-1 flex-1 rounded-full', analysing ? 'animate-pulse bg-primary/40' : stillBar)}
            />
          )}
          <span
            className={cn(
              'shrink-0 text-xs font-bold uppercase tracking-widest',
              analysing ? 'text-primary' : LABEL_TONES[item.phase],
            )}
          >
            {t(analysing ? 'transcriptionPhaseAnalyzing' : PHASE_KEYS[item.phase])}
          </span>
        </div>
        {reason !== null && <p className="m-0 text-sm text-error">{reason}</p>}
      </div>
    </div>
  );
});
