/*
 * The length of audio recorded here. A browser writes its recording (WebM, `MediaRecorder`) as a
 * stream and leaves the length out of the file, so the media element reports `Infinity`: the
 * player then shows `00:00 / 00:00` and no waveform. The recorder knows how long it recorded, and
 * hands it to the player as `knownDuration` (DS `WaveformPlayer`) through this map, keyed by the
 * file — the queue and the speaker dialog keep the same `File`.
 */
const lengths = new WeakMap<Blob, number>();

/** Remembers how long a recording is, in seconds. */
export function rememberRecordedDuration(file: Blob, seconds: number): void {
  if (Number.isFinite(seconds) && seconds > 0) lengths.set(file, seconds);
}

/** The length of a file recorded here, in seconds; `undefined` for any other file. */
export function recordedDuration(file: Blob | null | undefined): number | undefined {
  return file ? lengths.get(file) : undefined;
}
