import { useEffect, useRef, useState } from 'react';
import { ChevronDown, ChevronRight, Mic, MicOff, Square, TriangleAlert } from 'lucide-react';
import {
  Alert,
  AlertDescription,
  Button,
  Card,
  CardContent,
  CardStrip,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  formatTime,
  IconTile,
  LiveWaveform,
  Meter,
  StatusIndicator,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';
import { LANGUAGES, type JobSettings } from './types';
import { LANGUAGE_KEYS } from './languageLabels';
import { useAudioRecorder } from './useAudioRecorder';
import { setRecordingSession } from './recordingSession';

/** The choice for the browser's default input when it lists none of its own (before the microphone was allowed). */
const DEFAULT_DEVICE = 'default-device';

const NOTICE_KEYS = {
  denied: 'transcriptionRecordDenied',
  noDevice: 'transcriptionRecordNoDevice',
  unsupported: 'transcriptionRecordUnsupported',
} as const;

export interface RecordingCardProps {
  /** What the next files are transcribed with; the picker shows and changes it. */
  settings: JobSettings;
  onSettingsChange: (patch: Partial<JobSettings>) => void;
  /** A finished recording, as a file for the queue. */
  onRecorded: (file: File) => void;
}

/**
 * Records audio in the browser, as the Atlas proposal's „Aufnahme“ card: a start button and the
 * microphone on one line; while it records, the time and the level above them. The microphone
 * button opens the input, its level and what the transcript is made with.
 */
export function RecordingCard({ settings, onSettingsChange, onRecorded }: RecordingCardProps) {
  const { t } = useTheme();
  const [pickerOpen, setPickerOpen] = useState(false);
  const [keptOnInterrupt, setKeptOnInterrupt] = useState(false);
  const recorder = useAudioRecorder(
    (started) => t('transcriptionRecordFileName').replace('{date}', started),
    (file) => {
      setKeptOnInterrupt(file !== null);
      if (file) onRecorded(file);
    },
  );
  const recording = recorder.status === 'recording';
  const blocked = recorder.status === 'denied' || recorder.status === 'noDevice' || recorder.status === 'unsupported';

  /** An input's name; before the microphone was allowed the browser gives none. */
  const deviceName = (device: MediaDeviceInfo, index: number): string =>
    device.label || t('transcriptionRecordMicN').replace('{n}', String(index + 1));
  // The inputs the browser names (it gives ids only once the microphone was allowed). Chrome lists the
  // default as an input of its own („Default - …", id `default`); the others get a choice for it.
  const known = recorder.devices.filter((device) => device.deviceId);
  const browserDefault = known.find((device) => device.deviceId === 'default');
  const deviceChoices = [
    ...(browserDefault ? [] : [{ value: DEFAULT_DEVICE, label: t('transcriptionRecordDefaultMic') }]),
    ...known.map((device, index) => ({ value: device.deviceId, label: deviceName(device, index) })),
  ];
  const chosenValue = recorder.deviceId || (browserDefault ? 'default' : DEFAULT_DEVICE);
  const chosen = deviceChoices.find((choice) => choice.value === chosenValue);
  const chosenName = known.length > 0 && chosen ? chosen.label : t('transcriptionRecordChooseMic');

  const stop = async (): Promise<void> => {
    const file = await recorder.stop();
    if (file) onRecorded(file);
  };
  // The frame shows „Neue Aufnahme" while this records, and its „Transkription" stops it: it reaches
  // the newest `stop` through a ref, so a re-render does not re-register.
  const stopRef = useRef(stop);
  useEffect(() => {
    stopRef.current = stop;
  });
  useEffect(() => {
    if (!recording) return;
    setRecordingSession(() => void stopRef.current());
    return () => setRecordingSession(null);
  }, [recording]);

  return (
    <Card className="overflow-hidden">
      {recording && (
        // DS: a band across the card on the card's own surface (CardStrip, its line below); the state's
        // emblem is a round IconTile with a halo (`my-2`: the halo is a shadow and takes no room).
        <CardStrip className="flex flex-col items-center gap-3 text-center">
          <IconTile tone="primary" size="2xl" shape="circle" halo className="my-2">
            <Mic />
          </IconTile>
          <span className="font-headline-md text-headline-md font-semibold tabular-nums text-on-surface" role="timer" aria-live="off">
            {formatTime(recorder.elapsed)}
          </span>
          {/* DS LiveWaveform: the microphone's live level, the bars run from right to left; their
              colour is the text colour around them (DS: className stays for layout). Red is kept for
              nothing here: the running recording is the primary colour, as in the Atlas proposal. */}
          <div className="w-80 max-w-full text-primary">
            <LiveWaveform
              active
              mode="scrolling"
              // The newest level sits at the right edge: no fade there (DS: a level meter keeps 3:1).
              fadeEdges={false}
              deviceId={recorder.deviceId || undefined}
              height={40}
              // Speech averages low over the analysed band (a tenth to a quarter of full scale), so at the
              // default sensitivity the bars barely move: tripled, a normal voice fills about half to
              // three quarters of the height (louder clips at the top, 32px of the 40).
              sensitivity={3}
              // The Atlas proposal's bars: 4px wide, 3px apart, round (2px), at least 4px high — about 45
              // over the 320px, instead of the default's dense 3px/1px.
              barWidth={4}
              barGap={3}
              barRadius={2}
              barHeight={4}
              aria-label={t('transcriptionRecordLevel')}
            />
          </div>
          <p className="m-0 flex items-center gap-1 text-sm text-on-surface-variant">
            <StatusIndicator tone="neutral" />
            {t('transcriptionRecordRunning').replace('{device}', chosenName)}
          </p>
        </CardStrip>
      )}
      {/* DS: the row of controls is a CardStrip (16px above and below, 24px at the sides, as the Atlas
          proposal's row); the line above it comes from the recording band, so the strip has none. */}
      <CardStrip divider={null} className="flex flex-wrap items-center justify-between gap-4">
        {recording ? (
          <Button type="button" variant="outline" size="control" onClick={() => void stop()}>
            <Square aria-hidden="true" className="size-4" />
            {t('transcriptionRecordStop')}
          </Button>
        ) : (
          // The main action of the card: the primary colour. `size="control"`: one height with the
          // microphone picker beside it.
          <Button
            type="button"
            size="control"
            disabled={blocked}
            onClick={() => {
              setPickerOpen(false);
              void recorder.start();
            }}
          >
            <Mic aria-hidden="true" className="size-4" />
            {t('transcriptionRecordStart')}
          </Button>
        )}
        {/* DS DropdownMenu, as the Atlas proposal's picker (and ElevenLabs UI's MicSelector): the input
            level on top, the microphones as a choice, then the dictation settings. Opening it opens the
            microphone for its level (and asks for it the first time). */}
        <DropdownMenu
          open={pickerOpen}
          onOpenChange={(open) => {
            setPickerOpen(open);
            recorder.monitor(open);
          }}
        >
          {/* DS: `outline` has the framed field's border, surface and radius, so the picker reads as a
              choice field, as in the Atlas proposal; `size="control"` keeps it as tall as the start button. */}
          <DropdownMenuTrigger asChild>
            <Button type="button" variant="outline" size="control" className="w-80 max-w-full justify-start" disabled={recording}>
              <Mic aria-hidden="true" className="size-4 shrink-0 text-on-surface-variant" />
              <span className="min-w-0 flex-1 truncate text-left">{chosenName}</span>
              <ChevronDown aria-hidden="true" className="size-4 shrink-0 text-on-surface-variant" />
            </Button>
          </DropdownMenuTrigger>
          {/* Radix names the menu by its trigger (the chosen microphone). */}
          {/* The picker is 320px, its menu 380px from `sm` on („Sprache des Transkripts" and its value on
              one line), ending under the picker's right edge. On a phone, where the picker stands alone
              at the card's left, the menu is as wide as the picker, so it stays inside the card's edges;
              the name then wraps. */}
          <DropdownMenuContent
            align="end"
            collisionPadding={16}
            className="w-[var(--radix-dropdown-menu-trigger-width)] sm:w-95"
          >
            {blocked ? (
              // Without the microphone there is no level: say why where the level would be.
              <div className="px-1 py-1">
                <Alert tone="warning" icon={<MicOff />}>
                  <AlertDescription>{t(NOTICE_KEYS[recorder.status as keyof typeof NOTICE_KEYS])}</AlertDescription>
                </Alert>
              </div>
            ) : (
              <div className="flex items-center gap-3 px-3 py-2">
                <Mic aria-hidden="true" className="size-4 shrink-0 text-on-surface-variant" />
                <Meter
                  className="flex-1"
                  size="sm"
                  value={Math.round(recorder.level * 100)}
                  aria-label={t('transcriptionRecordLevel')}
                  getValueText={(value) => `${value} %`}
                />
              </div>
            )}
            <DropdownMenuRadioGroup
              aria-label={t('transcriptionRecordMicrophone')}
              value={chosenValue}
              onValueChange={(value) => recorder.setDeviceId(value === DEFAULT_DEVICE || value === 'default' ? '' : value)}
            >
              {/* The chosen microphone ends in a check, as in the Atlas proposal (DS `indicator="check"`). */}
              {deviceChoices.map((choice) => (
                <DropdownMenuRadioItem key={choice.value} value={choice.value} indicator="check">
                  {choice.label}
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuRadioGroup>
            <DropdownMenuSeparator />
            <DropdownMenuLabel>{t('transcriptionRecordSettings')}</DropdownMenuLabel>
            {/* As in the Atlas proposal: the row itself switches to the next language (Wie gesprochen →
                Deutsch → Englisch → …), no second menu; the menu stays open, so the new value shows at
                once and the row can be pressed again. The value is part of the row's name. */}
            <DropdownMenuItem
              onSelect={(event) => {
                event.preventDefault();
                const next = LANGUAGES[(LANGUAGES.indexOf(settings.language) + 1) % LANGUAGES.length];
                onSettingsChange({ language: next });
              }}
            >
              {/* The name wraps when the menu is narrow (a phone); the value keeps its one line beside it,
                  so the two never run into each other. */}
              <span className="min-w-0 flex-1">{t('transcriptionRecordLanguage')}</span>
              <span className="shrink-0 whitespace-nowrap text-on-surface-variant">{t(LANGUAGE_KEYS[settings.language])}</span>
              <ChevronRight aria-hidden="true" className="text-on-surface-variant" />
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </CardStrip>
      {recorder.status === 'interrupted' && (
        // Not blocking: the user can start again once the microphone is back.
        <CardContent>
          <Alert tone="warning" icon={<TriangleAlert />}>
            <AlertDescription>
              {t(keptOnInterrupt ? 'transcriptionRecordInterruptedKept' : 'transcriptionRecordInterrupted')}
            </AlertDescription>
          </Alert>
        </CardContent>
      )}
      {blocked && (
        // DS: an inline message is an Alert (Notice is deprecated).
        <CardContent>
          <Alert tone="warning" icon={<TriangleAlert />}>
            <AlertDescription>{t(NOTICE_KEYS[recorder.status as keyof typeof NOTICE_KEYS])}</AlertDescription>
          </Alert>
        </CardContent>
      )}
    </Card>
  );
}
