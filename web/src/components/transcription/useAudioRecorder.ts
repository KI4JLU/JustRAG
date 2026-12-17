import { useCallback, useEffect, useRef, useState } from 'react';
import { rememberRecordedDuration } from './recordedDuration';

/**
 * `idle`: nothing open. `monitoring`: the microphone is open for its level only (the picker is
 * shown). `recording`: the browser records. `denied`: the user or the browser refused the
 * microphone. `noDevice`: there is none. `unsupported`: the browser cannot record at all.
 */
export type RecorderStatus = 'idle' | 'monitoring' | 'recording' | 'interrupted' | 'denied' | 'noDevice' | 'unsupported';

export interface AudioRecorder {
  status: RecorderStatus;
  /** The audio inputs; their labels are empty until the microphone was allowed once. */
  devices: readonly MediaDeviceInfo[];
  /** The chosen input; empty for the browser's default. */
  deviceId: string;
  setDeviceId: (id: string) => void;
  /** Seconds since the recording started. */
  elapsed: number;
  /** The input level from 0 to 1, while the microphone is open. */
  level: number;
  /** Opens the microphone for its level (true) or closes it again (false); not while recording. */
  monitor: (on: boolean) => void;
  start: () => Promise<void>;
  /** Ends the recording; the recorded audio as a file, `null` when nothing was recorded. */
  stop: () => Promise<File | null>;
}

/** How often the level and the time are read, in ms. */
const SAMPLE_MS = 100;

/** The first container the browser can record into, and the extension its file gets. */
function recordingFormat(): { mimeType: string; extension: string } | null {
  if (typeof MediaRecorder === 'undefined') return null;
  const candidates = [
    { mimeType: 'audio/webm;codecs=opus', extension: 'webm' },
    { mimeType: 'audio/webm', extension: 'webm' },
    { mimeType: 'audio/mp4', extension: 'm4a' },
    { mimeType: 'audio/ogg;codecs=opus', extension: 'ogg' },
  ];
  return candidates.find((one) => MediaRecorder.isTypeSupported(one.mimeType)) ?? null;
}

function canRecord(): boolean {
  return typeof navigator !== 'undefined' && !!navigator.mediaDevices?.getUserMedia && recordingFormat() !== null;
}

/** „2026-12-14 15-30-12“: a time that is safe in a file name. */
function stamp(date: Date): string {
  const two = (n: number) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${two(date.getMonth() + 1)}-${two(date.getDate())} ${two(date.getHours())}-${two(date.getMinutes())}-${two(date.getSeconds())}`;
}

/**
 * Records from a microphone in the browser (MediaRecorder) and reads its level (Web Audio). The
 * microphone is asked for on the first `monitor(true)` or `start()`, so the permission prompt comes
 * when the user reaches for it, not when the page opens.
 *
 * @param fileName the recorded file's name without its extension, from the time it started
 * @param onInterrupted gets what was recorded when the browser ended the microphone mid-recording
 */
export function useAudioRecorder(
  fileName: (started: string) => string,
  onInterrupted?: (file: File | null) => void,
): AudioRecorder {
  const [status, setStatus] = useState<RecorderStatus>(() => (canRecord() ? 'idle' : 'unsupported'));
  const [devices, setDevices] = useState<readonly MediaDeviceInfo[]>([]);
  const [deviceId, setDeviceIdState] = useState('');
  const [elapsed, setElapsed] = useState(0);
  const [level, setLevel] = useState(0);

  const stream = useRef<MediaStream | null>(null);
  const context = useRef<AudioContext | null>(null);
  const analyser = useRef<AnalyserNode | null>(null);
  const timer = useRef<number | null>(null);
  const recorder = useRef<MediaRecorder | null>(null);
  const chunks = useRef<Blob[]>([]);
  const startedAt = useRef(0);
  const started = useRef<Date>(new Date());
  const monitoring = useRef(false);
  const name = useRef(fileName);
  const interrupted = useRef(onInterrupted);
  useEffect(() => {
    name.current = fileName;
    interrupted.current = onInterrupted;
  }, [fileName, onInterrupted]);
  /** Set once `stop` exists: what to do when the browser ends the open microphone. */
  const onEnded = useRef<() => void>(() => undefined);

  const listDevices = useCallback(async (): Promise<void> => {
    if (!navigator.mediaDevices?.enumerateDevices) return;
    const all = await navigator.mediaDevices.enumerateDevices();
    setDevices(all.filter((one) => one.kind === 'audioinput'));
  }, []);

  const close = useCallback((): void => {
    if (timer.current !== null) window.clearInterval(timer.current);
    timer.current = null;
    stream.current?.getTracks().forEach((track) => track.stop());
    stream.current = null;
    void context.current?.close().catch(() => undefined);
    context.current = null;
    analyser.current = null;
    setLevel(0);
  }, []);

  /** Opens the chosen microphone and starts reading its level; false when it could not be opened. */
  const open = useCallback(async (id: string): Promise<boolean> => {
    close();
    try {
      const media = await navigator.mediaDevices.getUserMedia({
        audio: id ? { deviceId: { exact: id } } : true,
      });
      stream.current = media;
      // The browser can end the microphone itself (unplugged, access revoked).
      media.getAudioTracks().forEach((track) =>
        track.addEventListener('ended', () => {
          if (stream.current === media) onEnded.current();
        }));
    } catch (error) {
      const kind = error instanceof DOMException ? error.name : '';
      setStatus(kind === 'NotFoundError' || kind === 'OverconstrainedError' ? 'noDevice' : 'denied');
      return false;
    }
    // Labels are only known once the microphone was allowed.
    void listDevices();
    const AudioContextClass = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (AudioContextClass) {
      const audio = new AudioContextClass();
      const node = audio.createAnalyser();
      node.fftSize = 1024;
      audio.createMediaStreamSource(stream.current).connect(node);
      context.current = audio;
      analyser.current = node;
      // Made after the permission prompt, the context may start suspended (autoplay policy, Safari):
      // then the analyser hears nothing and the level stays at 0. Ask it to run.
      if (audio.state === 'suspended') void audio.resume().catch(() => undefined);
    }
    const samples = new Uint8Array(1024);
    timer.current = window.setInterval(() => {
      const node = analyser.current;
      let next = 0;
      if (node) {
        node.getByteTimeDomainData(samples);
        let sum = 0;
        for (const sample of samples) {
          const centred = (sample - 128) / 128;
          sum += centred * centred;
        }
        // Speech sits low on the RMS scale: stretch it so a normal voice fills about half.
        next = Math.min(1, Math.sqrt(sum / samples.length) * 4);
      }
      setLevel(next);
      if (recorder.current?.state === 'recording') {
        setElapsed((performance.now() - startedAt.current) / 1000);
      }
    }, SAMPLE_MS);
    return true;
  }, [close, listDevices]);

  const monitor = useCallback((on: boolean): void => {
    monitoring.current = on;
    if (recorder.current) return;
    if (on) {
      if (status === 'unsupported') return;
      void open(deviceId).then((ok) => ok && monitoring.current && setStatus('monitoring'));
    } else {
      close();
      setStatus((now) => (now === 'monitoring' ? 'idle' : now));
    }
  }, [close, deviceId, open, status]);

  const setDeviceId = useCallback((id: string): void => {
    setDeviceIdState(id);
    // A switch while the level shows reopens on the new input; a running recording keeps its own.
    if (monitoring.current && !recorder.current) void open(id);
  }, [open]);

  const start = useCallback(async (): Promise<void> => {
    const format = recordingFormat();
    if (!format || recorder.current) return;
    if (!stream.current && !(await open(deviceId))) return;
    const media = stream.current;
    if (!media) return;
    chunks.current = [];
    const next = new MediaRecorder(media, { mimeType: format.mimeType });
    next.ondataavailable = (event) => {
      if (event.data.size > 0) chunks.current.push(event.data);
    };
    recorder.current = next;
    started.current = new Date();
    startedAt.current = performance.now();
    setElapsed(0);
    next.start(250);
    setStatus('recording');
  }, [deviceId, open]);

  const stop = useCallback((): Promise<File | null> => {
    const current = recorder.current;
    const format = recordingFormat();
    if (!current || !format) return Promise.resolve(null);
    return new Promise((resolve) => {
      // Read before `stop()`: its `onstop` comes later, and the wait for it is no recorded audio.
      const seconds = (performance.now() - startedAt.current) / 1000;
      current.onstop = () => {
        recorder.current = null;
        const blob = new Blob(chunks.current, { type: format.mimeType });
        chunks.current = [];
        if (monitoring.current) {
          setStatus('monitoring');
        } else {
          close();
          setStatus('idle');
        }
        if (blob.size === 0) {
          resolve(null);
          return;
        }
        const file = new File([blob], `${name.current(stamp(started.current))}.${format.extension}`, {
          type: format.mimeType.split(';')[0],
          lastModified: Date.now(),
        });
        // The file names no length of its own: the player is told it (`recordedDuration`).
        rememberRecordedDuration(file, seconds);
        resolve(file);
      };
      current.stop();
    });
  }, [close]);

  useEffect(() => {
    onEnded.current = () => {
      if (recorder.current) {
        // Keep what was recorded up to here.
        void stop().then((file) => {
          close();
          setStatus('interrupted');
          interrupted.current?.(file);
        });
      } else {
        close();
        setStatus('interrupted');
      }
    };
  }, [close, stop]);

  // Leaving the page drops a running recording and frees the microphone.
  useEffect(() => () => {
    const current = recorder.current;
    if (current) {
      current.onstop = null;
      if (current.state !== 'inactive') current.stop();
      recorder.current = null;
    }
    close();
  }, [close]);

  return { status, devices, deviceId, setDeviceId, elapsed, level, monitor, start, stop };
}
