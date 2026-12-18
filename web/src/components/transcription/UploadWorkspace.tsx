import { useEffect, useRef } from 'react';
import { useAppNav } from '../../contexts/AppNavContext';
import { Folder, FolderPlus, Play, Plus, Trash2, TriangleAlert, X } from 'lucide-react';
import { Alert, AlertAction, AlertDescription, AlertTitle, Button, Card, FileDropzone, ItemGroup, PanelSection } from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { useModalContext } from '../../contexts/ModalContext';
import { useToast } from '../../contexts/ToastContext';
import { QueueRow } from './QueueRow';
import type { QueueItem } from './queueStore';
import type { TranscriptionApi, TranscriptionConfig } from './types';
import { UploadSettings } from './UploadSettings';
import { useTranscriptionQueue } from './useTranscriptionQueue';
import { formatBytes, limitMegabytes } from './validation';

const REFUSED_KEYS = {
  unsupported: 'transcriptionRefusedUnsupported',
  tooLarge: 'transcriptionRefusedTooLarge',
  duplicate: 'transcriptionRefusedDuplicate',
} as const;

export interface UploadWorkspaceProps {
  config: TranscriptionConfig;
  api: TranscriptionApi;
}

/**
 * The upload queue: files are chosen or dropped, checked, shown with what they will be transcribed
 * with, and started together; each row then shows its phase and bar until the file is done.
 */
export function UploadWorkspace({ config, api }: UploadWorkspaceProps) {
  const { t } = useTheme();
  const { showConfirm } = useModalContext();
  const toast = useToast();
  const { onOpenTranscriptionResult } = useAppNav();
  const { queue, state } = useTranscriptionQueue(api, config.limits);
  const input = useRef<HTMLInputElement>(null);
  /** The transcript a „+“ opened the file chooser for; none when the drop area did. */
  const targetGroup = useRef<string | null>(null);
  const limitMb = limitMegabytes(config.limits.maxFileBytes);
  const canStart = state.items.some((item) => item.phase === 'ready');
  const totalBytes = state.items.reduce((sum, item) => sum + item.size, 0);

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
      if (files.length > 0) queue.addFiles(files);
    };
    window.addEventListener('dragover', onDragOver);
    window.addEventListener('drop', onDrop);
    return () => {
      window.removeEventListener('dragover', onDragOver);
      window.removeEventListener('drop', onDrop);
    };
  }, [queue]);

  const remove = async (item: QueueItem): Promise<void> => {
    // A file with a job on the server is deleted there: ask first.
    if (item.jobId !== null) {
      const confirmed = await showConfirm(
        t('transcriptionDeleteConfirm').replace('{name}', item.name),
        t('transcriptionDeleteTitle'),
        { tone: 'destructive', confirmLabel: t('transcriptionDelete') },
      );
      if (!confirmed) return;
    }
    if (!(await queue.remove(item.id))) toast.error(t('transcriptionDeleteFailed'));
  };

  const removeGroup = async (id: string, name: string): Promise<void> => {
    // A transcript with a file that has a job on the server is deleted there too: ask first.
    if (state.items.some((item) => item.groupId === id && item.jobId !== null)) {
      const confirmed = await showConfirm(
        t('transcriptionDeleteGroupConfirm').replace('{name}', name),
        t('transcriptionDeleteGroupTitle'),
        { tone: 'destructive', confirmLabel: t('transcriptionDelete') },
      );
      if (!confirmed) return;
    }
    if (!(await queue.removeGroup(id))) toast.error(t('transcriptionDeleteFailed'));
  };

  return (
    <div className="flex flex-col gap-stack-lg">
      {state.refused.length > 0 && (
        <Alert tone="warning" icon={<TriangleAlert />}>
          <AlertTitle>{t('transcriptionRefusedTitle')}</AlertTitle>
          <AlertDescription>
            <ul className="m-0 list-none p-0">
              {state.refused.map((file, index) => (
                <li key={`${file.name}-${index}`}>
                  {t(REFUSED_KEYS[file.reason])
                    .replace('{name}', file.name)
                    .replace('{size}', String(limitMb))}
                </li>
              ))}
            </ul>
          </AlertDescription>
          <AlertAction>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={t('transcriptionRefusedDismiss')}
              onClick={() => queue.dismissRefused()}
            >
              <X aria-hidden="true" className="size-4" />
            </Button>
          </AlertAction>
        </Alert>
      )}

      <FileDropzone
        title={t('transcriptionDropTitle')}
        hint={t('transcriptionDropHint').replace('{size}', String(limitMb))}
        onFiles={(files) => queue.addFiles(files)}
        onBrowse={() => input.current?.click()}
      />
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
          const group = targetGroup.current ?? undefined;
          targetGroup.current = null;
          if (chosen.length > 0) queue.addFiles(chosen, group);
        }}
      />

      {(state.items.length > 0 || state.groups.length > 0) && (
        <>
          <UploadSettings
            settings={state.settings}
            correctionOffered={config.llmCorrection}
            onChange={(patch) => queue.setSettings(patch)}
          />
          <PanelSection
            title={t('transcriptionQueueTitle').replace('{n}', String(state.items.length))}
            aside={
              <span className="text-sm text-on-surface-variant">
                {t('transcriptionQueueTotal').replace('{size}', formatBytes(totalBytes))}
              </span>
            }
          >
            <div className="flex flex-col gap-stack-md">
              {state.groups.map((group, index) => {
                const name = t('transcriptionGroupName').replace('{n}', String(index + 1));
                const files = state.items.filter((item) => item.groupId === group.id);
                return (
                  <section key={group.id} aria-label={name}>
                    <Card className="overflow-hidden">
                      <div className="flex items-center gap-3 border-b border-outline-variant bg-surface-container px-4 py-3">
                        <Folder aria-hidden="true" className="size-5 shrink-0 text-on-surface-variant" />
                        <span className="min-w-0 truncate font-medium text-on-surface">{name}</span>
                        <div className="ml-auto flex shrink-0 items-center gap-2">
                          <Button
                            type="button"
                            variant="outline"
                            size="icon"
                            aria-label={t('transcriptionGroupAddFiles').replace('{name}', name)}
                            onClick={() => {
                              targetGroup.current = group.id;
                              input.current?.click();
                            }}
                          >
                            <Plus aria-hidden="true" className="size-4" />
                          </Button>
                          <Button
                            type="button"
                            variant="ghost-destructive"
                            size="icon"
                            aria-label={t('transcriptionGroupDelete').replace('{name}', name)}
                            onClick={() => void removeGroup(group.id, name)}
                          >
                            <Trash2 aria-hidden="true" className="size-4" />
                          </Button>
                        </div>
                      </div>
                      {files.length > 0 ? (
                        <ItemGroup className="p-4">
                          {files.map((item) => (
                            <QueueRow
                              key={item.id}
                              item={item}
                              onRetry={(row) => queue.retry(row.id)}
                              onRemove={(row) => void remove(row)}
                              onOpenResult={
                                onOpenTranscriptionResult && ((row) => row.jobId && onOpenTranscriptionResult(row.jobId))
                              }
                            />
                          ))}
                        </ItemGroup>
                      ) : (
                        <p className="m-0 p-6 text-sm text-on-surface-variant">{t('transcriptionGroupEmpty')}</p>
                      )}
                    </Card>
                  </section>
                );
              })}
              <Button type="button" variant="outline" className="w-full justify-start" onClick={() => queue.addGroup()}>
                <FolderPlus aria-hidden="true" className="size-5" />
                {t('transcriptionGroupAdd')}
              </Button>
            </div>
          </PanelSection>
          <div className="flex flex-col items-center gap-2">
            <Button type="button" size="lg" disabled={!canStart} onClick={() => queue.start()}>
              <Play aria-hidden="true" className="size-4" />
              {t('transcriptionStart')}
            </Button>
            {/* A disabled button says nothing of why: every file is started already. */}
            {!canStart && <p className="m-0 text-sm text-on-surface-variant">{t('transcriptionNothingToStart')}</p>}
          </div>
        </>
      )}
    </div>
  );
}
