import { useCallback, useEffect, useRef, useState } from 'react';
import { useAppNav } from '../../contexts/AppNavContext';
import { FileText, Folder, Play, Plus, Trash2 } from 'lucide-react';
import {
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardStrip,
  CardTitle,
  Eyebrow,
  FileDropzone,
  InlineHint,
  IconAction,
  Sortable,
  SortableDropZone,
  SortableGroup,
  SortableItem,
  SortableOverlay,
  Spinner,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useModalContext } from '../../contexts/ModalContext';
import { useToast } from '../../contexts/ToastContext';
import { QueueRow } from './QueueRow';
import { RecordingCard } from './RecordingCard';
import { SpeakerDialog } from './SpeakerDialog';
import type { ItemPhase, QueueGroup, QueueItem, RefusedFile } from './queueStore';
import type { TranscriptionApi, TranscriptionConfig } from './types';
import { PageSettings } from '../shell/PageSettings';
import { UploadSettings } from './UploadSettings';
import { useTranscriptionQueue } from './useTranscriptionQueue';
import { formatBytes, limitMegabytes } from './validation';
import { formatLimit } from '../../utils/userErrors';

/** A file in these phases is being worked on: the start button shows it. */
const WORKING_PHASES: readonly ItemPhase[] = ['waiting', 'creating', 'uploading', 'queued', 'transcribing'];

/** A refused file's message: the texts an upload to „Mein Wissen“ shows, so the same refusal reads the same. */
const REFUSED_KEYS: Record<RefusedFile['reason'], string> = {
  unsupported: 'errorUnsupportedType',
  tooLarge: 'errorFileTooLargeLimit',
  duplicate: 'transcriptionRefusedDuplicate',
};

export interface UploadWorkspaceProps {
  config: TranscriptionConfig;
  api: TranscriptionApi;
}

/**
 * The upload queue: files are chosen or dropped, checked, shown with what they will be transcribed
 * with, and started together; each row then shows its phase and bar until the file is done.
 */
export function UploadWorkspace({ config, api }: UploadWorkspaceProps) {
  const { t, language } = useTheme();
  const { showConfirm } = useModalContext();
  const toast = useToast();
  const { onOpenTranscriptionResult } = useAppNav();
  const { queue, state } = useTranscriptionQueue(api, config.limits, config.speakerAnalysis);
  const input = useRef<HTMLInputElement>(null);
  /** The file whose voices the „Sprecher anpassen“ dialog names; none while it is closed. */
  const [adjusting, setAdjusting] = useState<string | null>(null);
  const limitMb = limitMegabytes(config.limits.maxFileBytes);
  const canStart = state.items.some((item) => item.phase === 'ready');
  // Files on their way (waiting for a slot, uploading, queued, being transcribed): the start button turns.
  const working = state.items.some((item) => WORKING_PHASES.includes(item.phase));
  const totalBytes = state.items.reduce((sum, item) => sum + item.size, 0);
  const maxFileBytes = config.limits.maxFileBytes;

  // The files the queue leaves out get one error toast, as an upload to „Mein Wissen“ does: the
  // first file's reason, then how many more were left out (DS: a refused upload is a toast).
  const addFiles = useCallback((files: readonly File[]): void => {
    const refused = queue.addFiles(files);
    if (refused.length === 0) return;
    const [first] = refused;
    const message = t(REFUSED_KEYS[first.reason])
      .replace('{name}', first.name)
      .replace('{limit}', formatLimit(maxFileBytes, language));
    toast.error(refused.length === 1
      ? message
      : `${message} ${t('uploadFailedMore').replace('{count}', String(refused.length - 1))}`);
  }, [queue, t, language, toast, maxFileBytes]);

  // Files dropped anywhere on the page go to the queue, not into the browser's own viewer. The
  // drop area takes its own drop first (it prevents the default); this is for the rest.
  useEffect(() => {
    const hasFiles = (event: DragEvent): boolean => event.dataTransfer?.types.includes('Files') ?? false;
    const onDragOver = (event: DragEvent): void => {
      if (hasFiles(event)) event.preventDefault();
    };
    const onDrop = (event: DragEvent): void => {
      if (event.defaultPrevented || !hasFiles(event)) return;
      event.preventDefault();
      const files = Array.from(event.dataTransfer?.files ?? []);
      if (files.length > 0) addFiles(files);
    };
    window.addEventListener('dragover', onDragOver);
    window.addEventListener('drop', onDrop);
    return () => {
      window.removeEventListener('dragover', onDragOver);
      window.removeEventListener('drop', onDrop);
    };
  }, [addFiles]);

  const remove = async (item: QueueItem): Promise<void> => {
    // As ki-chat: every file asks first, started or not (a job stops, the upload goes).
    const confirmed = await showConfirm(
      t('transcriptionDeleteConfirm').replace('{name}', item.name),
      t('transcriptionDeleteTitle'),
      { tone: 'destructive', confirmLabel: t('transcriptionDelete') },
    );
    if (!confirmed) return;
    if (!(await queue.remove(item.id))) toast.error(t('transcriptionDeleteFailed'));
  };

  const removeGroup = async (id: string): Promise<void> => {
    // As ki-chat: a transcript with files asks first and names them (running jobs stop, uploads go);
    // an empty one goes at once.
    const files = state.items.filter((item) => item.groupId === id);
    if (files.length > 0) {
      const names = files.map((item) => t('transcriptionQuotedName').replace('{name}', item.name)).join(', ');
      const confirmed = await showConfirm(
        t('transcriptionDeleteGroupConfirm').replace('{files}', names),
        t('transcriptionDeleteGroupTitle'),
        { tone: 'destructive', confirmLabel: t('transcriptionDelete') },
      );
      if (!confirmed) return;
    }
    if (!(await queue.removeGroup(id))) toast.error(t('transcriptionDeleteFailed'));
  };

  const hasQueue = state.items.length > 0 || state.groups.length > 0;

  /** A transcript's name by its place („Transkript 2“), until it has its own (started, or from the server). */
  const placeName = (index: number): string => t('transcriptionGroupName').replace('{n}', String(index + 1));
  const groupName = (group: QueueGroup, index: number): string => group.name ?? placeName(index);

  /** The ready files of a transcript, in their order: the ones that can be dragged. */
  const readyOf = (groupId: string): QueueItem[] =>
    state.items.filter((item) => item.groupId === groupId && item.phase === 'ready');
  const sortValue = Object.fromEntries(state.groups.map((group) => [group.id, readyOf(group.id).map((item) => item.id)]));

  const row = (item: QueueItem) => (
    <QueueRow
      key={item.id}
      item={item}
      onRetry={(one) => queue.retry(one.id)}
      onRemove={(one) => void remove(one)}
      onAdjustSpeakers={config.speakerAnalysis ? (one) => setAdjusting(one.id) : undefined}
    />
  );

  const browse = (
    <Button type="button" size={hasQueue ? 'sm' : 'default'} onClick={() => input.current?.click()}>
      {t('transcriptionBrowse')}
    </Button>
  );
  /**
   * The drop area. Alone on an empty page (DS `size="lg"`), as in the Atlas proposal: the title, what
   * else to do, the accepted files, then the button (`actionPlacement="end"`). Compact beside the list
   * once files are chosen.
   */
  const dropzone = hasQueue ? (
    <FileDropzone
      size="compact"
      title={t('transcriptionDropTitle')}
      hint={
        <>
          <span className="block">{t('transcriptionDropHint')}</span>
          <span className="block">{t('transcriptionDropLimit').replace('{size}', String(limitMb))}</span>
        </>
      }
      action={browse}
      onFiles={addFiles}
      onBrowse={() => input.current?.click()}
    />
  ) : (
    <FileDropzone
      size="lg"
      // 224px high instead of lg's 284: 20px inset top and bottom (lg: 40px) and 10px between icon,
      // text and button (lg: 20px); the 6px between the lines of text stay.
      className="gap-2.5 py-5"
      title={t('transcriptionFilesEmpty')}
      description={t('transcriptionFilesEmptyDescription')}
      hint={t('transcriptionFilesEmptyFormats').replace('{size}', String(limitMb))}
      action={browse}
      actionPlacement="end"
      onFiles={addFiles}
      onBrowse={() => input.current?.click()}
    />
  );

  return (
    <div className="flex flex-col gap-stack-lg">
      {/* eslint-disable-next-line design-system/no-raw-ui-elements -- a hidden file input, opened by the drop area */}
      <input
        ref={input}
        type="file"
        multiple
        hidden
        tabIndex={-1}
        onChange={(event) => {
          const chosen = Array.from(event.target.files ?? []);
          // The same file may be chosen again after it was removed.
          event.target.value = '';
          if (chosen.length > 0) addFiles(chosen);
        }}
      />

      {/* The recording card stands above the files in both states, as in the Atlas proposal's „Aufnahme" view.
          Rendered once, outside the switch below, so a file added while it records does not remount it and
          cut the recording off. */}
      <RecordingCard
        settings={state.settings}
        onSettingsChange={(patch) => queue.setSettings(patch)}
        onRecorded={(file) => addFiles([file])}
      />
      {!hasQueue ? (
        // The empty start, after the Atlas proposal's „Aufnahme“ view: record on top, the files below.
        // No file yet, so the list's place holds the drop area.
        <div className="flex flex-col gap-stack-lg">
          {/* DS card head: CardHeader + CardTitle (an h2, the card names a section of the page; size sm, 18px under the page title) + CardContent. */}
          <Card>
            <CardHeader>
              <CardTitle asChild size="sm">
                <h2>{t('transcriptionFilesTitle')}</h2>
              </CardTitle>
              <CardDescription>{t('transcriptionFilesHint')}</CardDescription>
            </CardHeader>
            {/* The drop area, then a quiet DS InlineHint under it (the Atlas proposal). */}
            <CardContent className="flex flex-col gap-4">
              {dropzone}
              <InlineHint>{t('transcriptionFilesElsewhere')}</InlineHint>
            </CardContent>
          </Card>
        </div>
      ) : (
        // As on the translator page: the work on the left; the settings are a button in the toolbar row
        // (a column beside the list, a card from the button, the frame's sheet on a phone).
        <PageSettings
          title={t('transcriptionSettingsTitle')}
          label={t('transcriptionSettingsLabel')}
          closeLabel={t('close')}
          settings={() => (
            <UploadSettings
              settings={state.settings}
              correctionOffered={config.llmCorrection}
              onChange={(patch) => queue.setSettings(patch)}
            />
          )}
        >
          <div className="flex min-w-0 flex-col gap-stack-lg">
            {/* One card, as ki-chat's file list: its title and the total size in the band, the groups below. */}
            <Sortable value={sortValue} strategy="vertical" onValueCommit={(next) => queue.arrangeReady(next)}>
              <Card className="overflow-hidden">
                {/* A plain 52px header as ki-chat's list: the count in bold on the start side, the total size small and in capitals on the end side. */}
                <CardStrip size="sm" className="flex items-center justify-between gap-stack-md">
                  <h2 className="m-0 shrink-0 text-lg font-bold text-on-surface">
                    {t('transcriptionQueueTitle').replace('{n}', String(state.items.length))}
                  </h2>
                  <Eyebrow tone="muted" className="min-w-0 truncate">
                    {t('transcriptionQueueTotal').replace('{size}', formatBytes(totalBytes))}
                  </Eyebrow>
                </CardStrip>
                {state.groups.map((group, index) => {
                  const name = groupName(group, index);
                  const files = state.items.filter((item) => item.groupId === group.id);
                  // One transcript of all its files, as ki-chat's: it opens once every file is done.
                  const finished = files.length > 0 && files.every((item) => item.phase === 'completed' && item.jobId !== null);
                  return (
                    <section key={group.id} aria-label={name} className="border-b border-outline-variant last:border-b-0">
                      {/* The group's row as in ki-chat: a tinted band, its name bold and quiet, two small outlined buttons. */}
                      <CardStrip tone="muted" size="sm" className="flex items-center gap-3">
                        <Folder aria-hidden="true" className="size-4 shrink-0 text-on-surface-variant" />
                        <span className="min-w-0 truncate text-sm font-bold text-on-surface-variant">{name}</span>
                        <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
                        {/* A finished transcript is opened from here: one button for the text of all its files. */}
                        {onOpenTranscriptionResult && finished && (
                          <Button type="button" size="sm" onClick={() => onOpenTranscriptionResult(group.id)}>
                            <FileText aria-hidden="true" className="size-4" />
                            {t('transcriptionOpenGroup').replace('{name}', name)}
                          </Button>
                        )}
                        {/* As in ki-chat, the plus makes a new, empty transcript at the end (the next files go there); a finished transcript has none. */}
                        {!finished && (
                          <IconAction
                            size="icon-sm"
                            variant="outline"
                            label={t('transcriptionGroupAdd')}
                            onClick={() => queue.addGroup()}
                          >
                            <Plus aria-hidden="true" className="size-4" />
                          </IconAction>
                        )}
                        {/* An icon-only button names itself in a tooltip (DS IconAction), as the plus beside it. */}
                        <IconAction
                          size="icon-sm"
                          variant="ghost-destructive"
                          label={t('transcriptionGroupDelete').replace('{name}', name)}
                          onClick={() => void removeGroup(group.id)}
                        >
                          <Trash2 aria-hidden="true" className="size-4" />
                        </IconAction>
                      </div>
                    </CardStrip>
                    {files.length === 0 && (
                        <p className="m-0 px-5 py-4 text-sm text-on-surface-variant">{t('transcriptionGroupEmpty')}</p>
                      )}
                      <div role="list">
                        {/* A file with a job stays where it is; only the ready ones can be dragged. */}
                        {files
                          .filter((item) => item.phase !== 'ready')
                          .map((item) => row(item))}
                        {readyOf(group.id).length > 0 ? (
                          <SortableGroup value={group.id} items={readyOf(group.id).map((item) => item.id)}>
                            {readyOf(group.id).map((item) => (
                              <SortableItem key={item.id} value={item.id} asChild>
                                {row(item)}
                              </SortableItem>
                            ))}
                          </SortableGroup>
                        ) : (
                          <SortableDropZone group={group.id}>{t('transcriptionMoveHere')}</SortableDropZone>
                        )}
                      </div>
                    </section>
                  );
                })}
              </Card>
              <SortableOverlay lift="row">
                {({ value }) => {
                  const carried = state.items.find((item) => item.id === value);
                  return carried ? row(carried) : null;
                }}
              </SortableOverlay>
            </Sortable>
            {dropzone}
            <div className="flex flex-col items-center gap-2">
              <Button type="button" size="lg" disabled={!canStart} onClick={() => queue.start((_id, index) => placeName(index))}>
                {/* As ki-chat (`.start-btn-spinner`): while the started files are worked on and none waits to
                    start, a ring turns where the play icon was. Decorative here: each row says its own state. */}
                {working && !canStart ? (
                  <Spinner size="sm" aria-hidden="true" />
                ) : (
                  <Play aria-hidden="true" className="size-4" />
                )}
                {/* ki-chat's words meanwhile: „Transkription läuft …“. */}
                {t(working && !canStart ? 'transcriptionRunning' : 'transcriptionStart')}
              </Button>
              {/* A disabled button says nothing of why: every file is started already. */}
              {!canStart && <p className="m-0 text-sm text-on-surface-variant">{t('transcriptionNothingToStart')}</p>}
            </div>
          </div>
        </PageSettings>
      )}
      <SpeakerDialog
        open={adjusting !== null}
        item={state.items.find((one) => one.id === adjusting) ?? null}
        onSave={(voices) => adjusting && queue.setVoices(adjusting, voices)}
        onRerun={() => adjusting && queue.reanalyze(adjusting)}
        onClose={() => setAdjusting(null)}
      />
    </div>
  );
}
