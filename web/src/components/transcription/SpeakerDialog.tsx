import { useEffect, useId, useRef, useState } from 'react';
import { Pencil, Plus, RefreshCw, Trash2, TriangleAlert } from 'lucide-react';
import {
  Alert,
  AlertDescription,
  Button,
  Card,
  ChipGrid,
  cn,
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  IconAction,
  InlineConfirm,
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
  Label,
  NotchedInput,
  PlayingIndicator,
  Separator,
  SkeletonCover,
  Spinner,
  SpeakerColorPicker,
  WaveformPlayer,
  type SpeakerColor,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { usePlayerLabels } from './usePlayerLabels';
import { useSpeakerColorLabels } from './useSpeakerColorLabels';
import { VoiceFormSkeleton } from './TranscriptionSkeletons';
import { defaultSpeakerColor, nextSpeakerColor } from './blocks';
import type { QueueItem } from './queueStore';
import type { SpeakerVoice } from './types';
import { recordedDuration } from './recordedDuration';

/** A name that says nothing: empty, or one of the default „Stimme 1“, „Sprecher 2“ … that a voice starts with. */
const DEFAULT_NAME = /^(Stimme|Voice|Sprecher|Sprecherin|Speaker)\s*\d*$/i;

/** Seconds a sample the user adds lasts, and the gap after the last one. */
const SAMPLE_LENGTH = 4;
const SAMPLE_GAP = 8;

/** `mm:ss` of a time in seconds. */
function formatClock(seconds: number): string {
  const whole = Math.max(0, Math.floor(seconds));
  return `${String(Math.floor(whole / 60)).padStart(2, '0')}:${String(whole % 60).padStart(2, '0')}`;
}

/** Seconds of `mm:ss` (or of a plain number of seconds); `null` when the text is neither. */
function parseClock(text: string): number | null {
  const value = text.trim().replace(',', '.');
  const clock = /^(\d{1,3}):([0-5]?\d)(?:\.(\d+))?$/.exec(value);
  if (clock) return Number(clock[1]) * 60 + Number(clock[2]) + (clock[3] ? Number(`0.${clock[3]}`) : 0);
  return /^\d+(\.\d+)?$/.test(value) ? Number(value) : null;
}

export interface SpeakerDialogProps {
  open: boolean;
  /** The file whose voices are named; `null` while no file is. */
  item: QueueItem | null;
  /** The voices as the user edited them, when they save. */
  onSave: (voices: SpeakerVoice[]) => void;
  /** Runs the analysis of the file again. */
  onRerun: () => void;
  onClose: () => void;
}

/**
 * „Sprecher anpassen“, as in ki-chat: the voices the analysis found in a file that is not started
 * yet, each with a coloured dot, its name, a button to take it out, stretches of it to listen to and
 * one to add another, and a block to put in a voice the analysis missed. A voice left with its
 * default name counts as without a name. The analysis can be run again: while it runs the form stays as
 * it is, at its height, and only disabled (its button says it works); the new voices replace it once
 * they come — one change, and only when the data did change. A run that fails leaves the form as it was.
 */
export function SpeakerDialog({ open, item, onSave, onRerun, onClose }: SpeakerDialogProps) {
  const { t } = useTheme();
  const analysing = item?.analysis === 'processing';
  // The form shows the voices found so far: also while they are looked for again, and when that failed.
  const showForm = item !== null && item.voices.length > 0 && item.analysis !== 'none';
  return (
    <Dialog open={open && item !== null} onOpenChange={(next) => !next && onClose()}>
      <DialogContent size="xl" scrollable="body">
        <DialogHeader>
          <div className="flex flex-wrap items-start justify-between gap-3 pr-10">
            <div className="flex min-w-0 flex-col gap-1.5 text-left">
              <DialogTitle>{t('transcriptionSpeakersAdjust')}</DialogTitle>
              <DialogDescription className="break-all">{item?.name}</DialogDescription>
            </div>
            {/* While it runs the button says so, as the file's row does, and cannot be pressed again. */}
            <Button type="button" variant="outline" disabled={analysing} onClick={onRerun}>
              {analysing ? <Spinner size="sm" aria-hidden="true" /> : <RefreshCw aria-hidden="true" className="size-4" />}
              {analysing ? t('transcriptionPhaseAnalyzing') : t('transcriptionSpeakersRerun')}
            </Button>
          </div>
        </DialogHeader>
        {/* What a sighted user reads on the button, a screen reader hears: the analysis runs (always in the tree, so it is heard). */}
        <p role="status" className="sr-only">
          {analysing && showForm ? t('transcriptionSpeakersWorking') : ''}
        </p>
        {item && (
          <div className="flex min-h-0 flex-col gap-stack-md">
            {showForm ? (
              // The form starts again from the new voices once a run found them (its editors close then), not before.
              <VoiceForm
                key={item.analysisRun}
                file={item.file}
                voices={item.voices}
                busy={analysing}
                failed={item.analysis === 'failed'}
                onSave={(voices) => {
                  onSave(voices);
                  onClose();
                }}
                onClose={onClose}
              />
            ) : (
              <>
                <DialogBody>
                  {analysing ? (
                    // The form's own shape while the voices are found (DS Skeleton), not a spinner.
                    <VoiceFormSkeleton label={t('transcriptionSpeakersWorking')} />
                  ) : (
                    <Alert tone="warning" icon={<TriangleAlert />}>
                      <AlertDescription>{t('transcriptionSpeakersFailed')}</AlertDescription>
                    </Alert>
                  )}
                </DialogBody>
                <DialogFooter>
                  <Button type="button" variant="outline" onClick={onClose}>
                    {t('close')}
                  </Button>
                </DialogFooter>
              </>
            )}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

/** A voice as the form holds it: its name as typed (the default when it has none), its colour and its stretches. */
interface Draft {
  id: string;
  name: string;
  color: SpeakerColor;
  samples: SpeakerVoice['samples'][number][];
}

interface VoiceFormProps {
  file: File | null;
  voices: readonly SpeakerVoice[];
  /** The analysis runs again: the form keeps its content and height, all of it disabled. */
  busy: boolean;
  /** The last run failed: the form shows the voices found before, with a word that it failed. */
  failed: boolean;
  onSave: (voices: SpeakerVoice[]) => void;
  onClose: () => void;
}

function VoiceForm({ file, voices, busy, failed, onSave, onClose }: VoiceFormProps) {
  const { t } = useTheme();
  const defaultName = (position: number): string => t('transcriptionVoiceName').replace('{n}', String(position));
  const colorLabels = useSpeakerColorLabels();
  const [drafts, setDrafts] = useState<Draft[]>(() =>
    voices.map((voice, index) => ({
      id: voice.id,
      name: voice.name || defaultName(index + 1),
      color: voice.color ?? defaultSpeakerColor(index),
      samples: [...voice.samples],
    })),
  );
  const added = useRef(0);
  const player = useRef<HTMLAudioElement | null>(null);
  const stopAt = useRef<number | null>(null);
  /** The stretch being played: `voice id:place`. */
  const [playing, setPlaying] = useState<string | null>(null);
  /** The stretch whose start and end are being edited (the panel under its voice's chips): `voice id:place`. */
  const [editing, setEditing] = useState<string | null>(null);

  // A stretch plays from the browser's own copy of the file, up to where the stretch ends.
  useEffect(() => {
    if (!file) return;
    const url = URL.createObjectURL(file);
    const audio = new Audio(url);
    audio.preload = 'metadata';
    audio.addEventListener('timeupdate', () => {
      if (stopAt.current !== null && audio.currentTime >= stopAt.current) {
        audio.pause();
        stopAt.current = null;
        setPlaying(null);
      }
    });
    audio.addEventListener('ended', () => setPlaying(null));
    player.current = audio;
    return () => {
      audio.pause();
      player.current = null;
      URL.revokeObjectURL(url);
    };
  }, [file]);

  // A run starts: what plays stops (a chip's stretch, an editor's waveform), the form is only to look at.
  const body = useRef<HTMLFieldSetElement>(null);
  useEffect(() => {
    if (!busy) return;
    player.current?.pause();
    stopAt.current = null;
    body.current?.querySelectorAll('audio').forEach((audio) => audio.pause());
  }, [busy]);
  if (busy && playing !== null) setPlaying(null);

  const toggleSample = (key: string, sample: { start: number; end: number }): void => {
    const audio = player.current;
    if (!audio) return;
    if (playing === key) {
      audio.pause();
      stopAt.current = null;
      setPlaying(null);
      return;
    }
    stopAt.current = sample.end;
    audio.currentTime = sample.start;
    setPlaying(key);
    void audio.play();
  };

  const update = (id: string, patch: (draft: Draft) => Draft): void =>
    setDrafts((current) => current.map((draft) => (draft.id === id ? patch(draft) : draft)));

  /** Another stretch after the last one, while the file is long enough for it. */
  const addSample = (id: string): void => {
    // The new stretch opens its editor at once, as the plus does in ki-chat.
    setEditing(`${id}:${drafts.find((draft) => draft.id === id)?.samples.length ?? 0}`);
    update(id, (draft) => {
      const last = draft.samples[draft.samples.length - 1];
      const start = last ? last.end + SAMPLE_GAP : 0;
      return { ...draft, samples: [...draft.samples, { start, end: start + SAMPLE_LENGTH }] };
    });
  };

  const save = (): void =>
    onSave(
      drafts.map((draft) => ({
        id: draft.id,
        // A name that is still a default says nothing: the voice stays without one.
        name: DEFAULT_NAME.test(draft.name.trim()) ? '' : draft.name.trim(),
        color: draft.color,
        samples: draft.samples,
      })),
    );

  return (
    <>
      <DialogBody>
        {failed && (
          <Alert tone="warning" icon={<TriangleAlert />} className="mb-stack-md">
            <AlertDescription>{t('transcriptionSpeakersFailed')}</AlertDescription>
          </Alert>
        )}
        {/* While the analysis runs again: the same composition at the same height, every element a skeleton in its own
            place and measures (DS SkeletonCover; the developer's choice, 10.12.2026), nothing reachable (a disabled,
            `inert` fieldset) and the region busy. */}
        <fieldset ref={body} disabled={busy} inert={busy} aria-busy={busy} className="m-0 min-w-0 border-0 p-0">
          <ul className="m-0 flex list-none flex-col gap-stack-md p-0">
            {drafts.map((draft, index) => {
              const number = String(index + 1);
              const fieldId = `voice-${draft.id}`;
              return (
                <li key={draft.id}>
                  <Card className="flex flex-col gap-stack-md p-4">
                    {/* As ki-chat: the label on the field's frame; dot, field and trash centred on one row. */}
                    <div className="flex items-center gap-3">
                      {/* As ki-chat: the dot picks the voice's colour; it is kept with „Speichern“, as the name. */}
                      <SkeletonCover active={busy} shape="circle" className="shrink-0">
                        <SpeakerColorPicker
                          value={draft.color}
                          onChange={(color) => update(draft.id, (current) => ({ ...current, color }))}
                          label={t('transcriptionVoiceColor').replace('{name}', draft.name.trim() || t('transcriptionVoiceName').replace('{n}', number))}
                          labels={colorLabels}
                          // Covered while the analysis runs: disabled, its open palette closes (it is in a portal).
                          disabled={busy}
                        />
                      </SkeletonCover>
                      <SkeletonCover active={busy} className="min-w-0 flex-1">
                        <NotchedInput
                          id={fieldId}
                          label={t('transcriptionVoiceName').replace('{n}', number)}
                          value={draft.name}
                          aria-label={t('transcriptionVoiceNameField').replace('{n}', number)}
                          onChange={(event) => update(draft.id, (current) => ({ ...current, name: event.target.value }))}
                        />
                      </SkeletonCover>
                      <SkeletonCover active={busy} className="shrink-0">
                        <IconAction
                          size="icon-sm"
                          variant="ghost-destructive"
                          label={t('transcriptionVoiceRemove').replace('{n}', number)}
                          onClick={() => setDrafts((current) => current.filter((one) => one.id !== draft.id))}
                        >
                          <Trash2 aria-hidden="true" className="size-4" />
                        </IconAction>
                      </SkeletonCover>
                    </div>
                    <Separator />
                    {/* The samples in equal columns (DS ChipGrid: 5 where the dialog is wide enough, else 3 or 2), row under
                        row; the plus in a column of its own beside the first row (the developer's sketch, 10.12.2026). */}
                    <ChipGrid
                      action={
                        <SkeletonCover active={busy}>
                          <IconAction
                            size="icon-sm"
                            variant="dashed"
                            label={t('transcriptionSampleAdd')}
                            onClick={() => addSample(draft.id)}
                          >
                            <Plus aria-hidden="true" className="size-4" />
                          </IconAction>
                        </SkeletonCover>
                      }
                    >
                      {draft.samples.map((sample, sampleIndex) => {
                        const key = `${draft.id}:${sampleIndex}`;
                        return (
                          // The pencil sits over the end of the chip and shows when the chip is pointed at or focused.
                          <SkeletonCover key={key} active={busy} className="w-full min-w-0">
                          <div className="group/chip relative min-w-0">
                            <Button
                              type="button"
                              variant="chip"
                              size="sm"
                              // As ki-chat: 12px each side; the room for the pencil only while it shows (pointed at,
                              // keyboard focus, being edited) and never while the sample plays: the label stays whole.
                              className={cn(
                                'w-full gap-1.5 px-3',
                                playing !== key && 'group-hover/chip:pr-9 group-has-[:focus-visible]/chip:pr-9',
                                playing !== key && editing === key && 'pr-9',
                              )}
                              disabled={file === null}
                              aria-pressed={playing === key}
                              aria-label={t('transcriptionVoiceSampleNamed')
                                .replace('{s}', String(sampleIndex + 1))
                                .replace('{n}', number)}
                              onClick={() => toggleSample(key, sample)}
                            >
                              {/* As ki-chat: the sample that plays shows a speaker whose arcs come in turn. */}
                              {playing === key && <PlayingIndicator className="size-3.5" />}
                              {t('transcriptionVoiceSample').replace('{s}', String(sampleIndex + 1))}
                            </Button>
                            {/* While the sample plays the chip shows the sounding speaker and its whole label, no pencil (ki-chat). */}
                            {playing !== key && (
                              <span
                                className={
                                  editing === key
                                    ? 'absolute right-1 top-1/2 flex -translate-y-1/2 items-center'
                                    : // On hover, or on keyboard focus — not left standing after a click (the chip keeps the focus).
                                      'absolute right-1 top-1/2 hidden -translate-y-1/2 items-center group-has-[:focus-visible]/chip:flex group-hover/chip:flex'
                                }
                              >
                                {/* A rule parts the pencil from the label, as the chevron of a split button (ButtonGroupSeparator). */}
                                <Separator orientation="vertical" className="data-[orientation=vertical]:h-4" />
                                {/* 24px, so rule and pencil fit the room the chip leaves them (pr-9) with air before the label. */}
                                <IconAction
                                  size="icon-sm"
                                  variant="bare"
                                  className="size-6"
                                  aria-pressed={editing === key}
                                  label={t('transcriptionSampleEdit')
                                    .replace('{s}', String(sampleIndex + 1))
                                    .replace('{n}', number)}
                                  onClick={() => setEditing(editing === key ? null : key)}
                                >
                                  <Pencil aria-hidden="true" className="size-3.5" />
                                </IconAction>
                              </span>
                            )}
                          </div>
                          </SkeletonCover>
                        );
                      })}
                    </ChipGrid>
                    {editing?.startsWith(`${draft.id}:`) && (
                      <SampleEditor
                        key={editing}
                        busy={busy}
                        file={file}
                        sample={draft.samples[Number(editing.split(':')[1])]}
                        onChange={(sample) =>
                          update(draft.id, (current) => ({
                            ...current,
                            samples: current.samples.map((one, at) => (at === Number(editing.split(':')[1]) ? sample : one)),
                          }))
                        }
                        onDelete={() => {
                          const at = Number(editing.split(':')[1]);
                          update(draft.id, (current) => ({ ...current, samples: current.samples.filter((_one, place) => place !== at) }));
                          setEditing(null);
                        }}
                      />
                    )}
                  </Card>
                </li>
              );
            })}
          </ul>
          {/* A voice the analysis missed, as ki-chat's dashed slot: it has no stretches yet, they are added with the plus. */}
          <SkeletonCover active={busy} className="mt-stack-md w-full">
          <Button
            type="button"
            variant="dashed"
            className="h-18 w-full"
            onClick={() => {
              added.current += 1;
              setDrafts((current) => [
                ...current,
                {
                  id: `voice-added-${added.current}`,
                  name: defaultName(current.length + 1),
                  color: nextSpeakerColor(current.map((one) => one.color)),
                  samples: [],
                },
              ]);
            }}
          >
            <Plus aria-hidden="true" className="size-4" />
            {t('transcriptionVoiceAdd')}
          </Button>
          </SkeletonCover>
        </fieldset>
      </DialogBody>
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>
          {t('close')}
        </Button>
        <Button type="button" disabled={busy} onClick={save}>
          {t('save')}
        </Button>
      </DialogFooter>
    </>
  );
}

interface SampleEditorProps {
  /** The analysis runs again: the editor keeps its place and size, its parts in skeleton. */
  busy: boolean;
  /** The file the stretch is cut from: its waveform, and what plays. `null` (a job restored from the server): no player. */
  file: File | null;
  sample: { start: number; end: number } | undefined;
  onChange: (sample: { start: number; end: number }) => void;
  onDelete: () => void;
}

/**
 * The panel under a voice's chips for one stretch, as ki-chat's sample editor: the file's waveform
 * with the stretch marked and two handles on its edges (play plays the stretch), where it starts
 * and ends as `mm:ss` below, and the trash that asks in its place.
 */
function SampleEditor({ busy, file, sample, onChange, onDelete }: SampleEditorProps) {
  const { t } = useTheme();
  const labels = usePlayerLabels();
  if (!sample) return null;
  const fields = (
    <div className="flex min-w-0 gap-2">
      <ClockField
        label={t('transcriptionSampleStart')}
        seconds={sample.start}
        onCommit={(start) => onChange({ start, end: Math.max(sample.end, start + 1) })}
      />
      <ClockField
        label={t('transcriptionSampleEnd')}
        seconds={sample.end}
        onCommit={(end) => onChange({ start: Math.min(sample.start, Math.max(0, end - 1)), end })}
      />
    </div>
  );
  return (
    <div className="flex items-center gap-3 rounded-xl border border-outline-variant bg-surface-container-low p-3">
      <SkeletonCover active={busy} className="min-w-0 flex-1">
        {/* As ki-chat: the fields under the waveform, as wide as it; the play button centred beside both. */}
        {file !== null ? (
          <WaveformPlayer
            source={file}
            name={file.name}
            knownDuration={recordedDuration(file)}
            labels={labels}
            compact
            density="dense"
            region={sample}
            onRegionChange={onChange}
            below={fields}
          />
        ) : (
          fields
        )}
      </SkeletonCover>
      {/* No „Fertig“, as ki-chat: the chip's pencil closes the editor. The trash asks in its place (✕ / ✓). */}
      <SkeletonCover active={busy} className="shrink-0">
        <InlineConfirm
          label={t('transcriptionSampleDelete')}
          icon={<Trash2 aria-hidden="true" className="size-4" />}
          confirmLabel={t('confirm')}
          cancelLabel={t('cancel')}
          onConfirm={onDelete}
        />
      </SkeletonCover>
    </div>
  );
}

/** A time as `mm:ss`: typed freely, taken when the field is left or Enter is pressed, put back when it does not read. */
function ClockField({ label, seconds, onCommit }: { label: string; seconds: number; onCommit: (seconds: number) => void }) {
  const id = useId();
  const [text, setText] = useState(() => formatClock(seconds));
  // A handle dragged on the waveform moves the time: the field follows (set while rendering, not in an effect).
  const [shown, setShown] = useState(seconds);
  if (shown !== seconds) {
    setShown(seconds);
    setText(formatClock(seconds));
  }
  const commit = (): void => {
    const parsed = parseClock(text);
    if (parsed === null) setText(formatClock(seconds));
    else {
      onCommit(parsed);
      setText(formatClock(parsed));
    }
  };
  // As ki-chat's editor: one box, the label inside it before the value („Anfang: 02:20“).
  return (
    <InputGroup size="sm" className="min-w-0 flex-1">
      <InputGroupAddon>
        {/* The colon sits on the label as ki-chat's „Start:“ (the addon's gap would part them); the field's name stays „Anfang“. */}
        <Label htmlFor={id}>
          {label}
          <span aria-hidden="true">:</span>
        </Label>
      </InputGroupAddon>
      <InputGroupInput
        id={id}
        inputMode="numeric"
        value={text}
        onChange={(event) => setText(event.target.value)}
        onBlur={commit}
        onKeyDown={(event) => {
          if (event.key === 'Enter') {
            event.preventDefault();
            commit();
          }
        }}
      />
    </InputGroup>
  );
}
