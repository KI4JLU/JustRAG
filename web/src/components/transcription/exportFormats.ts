import type { Segment } from './types';

/*
 * The documents the Export tab makes from a result, all in the browser: subtitles (SRT, WebVTT) and
 * the raw data (JSON). The plain text is `exportText.ts`.
 */

export type SubtitleFormat = 'srt' | 'vtt';

/** A cue is at least this long, so a segment without a length still shows. */
const MIN_CUE_SECONDS = 0.5;

/** `HH:MM:SS` and the milliseconds with the separator of the format (`,` in SRT, `.` in WebVTT). */
function clock(seconds: number, separator: ',' | '.'): string {
  const total = Math.max(0, Math.round((Number.isFinite(seconds) ? seconds : 0) * 1000));
  const ms = total % 1000;
  const whole = Math.floor(total / 1000);
  const pad = (value: number, size = 2): string => String(value).padStart(size, '0');
  return `${pad(Math.floor(whole / 3600))}:${pad(Math.floor((whole % 3600) / 60))}:${pad(whole % 60)}${separator}${pad(ms, 3)}`;
}

export const srtTime = (seconds: number): string => clock(seconds, ',');
export const vttTime = (seconds: number): string => clock(seconds, '.');

/**
 * Subtitles from the segments, one cue each. A named speaker leads the cue (`Anna: text`); a
 * segment without text is left out, and the cues are numbered by what is left.
 */
export function subtitlesText(segments: readonly Segment[], format: SubtitleFormat, names = true): string {
  const time = format === 'srt' ? srtTime : vttTime;
  const cues = segments
    .filter((segment) => segment.text.trim() !== '')
    .map((segment) => {
      const end = segment.end > segment.start ? segment.end : segment.start + MIN_CUE_SECONDS;
      // „Sprechernamen" (the Atlas proposal): the speaker before the words, or the words alone.
      const text = names && segment.speaker?.trim() ? `${segment.speaker.trim()}: ${segment.text.trim()}` : segment.text.trim();
      return { start: segment.start, end, text };
    });
  if (format === 'srt') {
    return cues.map((cue, index) => `${index + 1}\n${time(cue.start)} --> ${time(cue.end)}\n${cue.text}\n`).join('\n');
  }
  return `WEBVTT\n\n${cues.map((cue) => `${time(cue.start)} --> ${time(cue.end)}\n${cue.text}\n`).join('\n')}`;
}

/** The raw data: what the server answered, as JSON for other tools. */
export function jsonText(
  meta: { filename: string; language: string | null; duration: number | null },
  segments: readonly Segment[],
): string {
  return `${JSON.stringify(
    {
      filename: meta.filename,
      language: meta.language,
      duration: meta.duration,
      segments: segments.map(({ id, start, end, text, speaker }) => ({ id, start, end, text, speaker })),
    },
    null,
    2,
  )}\n`;
}
