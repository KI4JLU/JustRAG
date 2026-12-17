import { describe, expect, it } from 'vitest';
import { jsonText, srtTime, subtitlesText, vttTime } from './exportFormats';
import type { Segment } from './types';

const segments: Segment[] = [
  { id: 0, start: 0, end: 4.5, text: 'Guten Morgen.', speaker: 'Anna' },
  { id: 1, start: 4.5, end: 9.25, text: ' Willkommen. ', speaker: null },
];

// ORACLES: the clock times and files written out by hand (SRT and WebVTT as the formats define them).
describe('srtTime / vttTime', () => {
  it('count hours, minutes, seconds and milliseconds, with the separator of the format', () => {
    expect(srtTime(0)).toBe('00:00:00,000');
    expect(srtTime(3725.5)).toBe('01:02:05,500');
    expect(vttTime(3725.5)).toBe('01:02:05.500');
    expect(srtTime(59.9996)).toBe('00:01:00,000');
  });

  it('show zero for anything that is no time', () => {
    expect(srtTime(-3)).toBe('00:00:00,000');
    expect(srtTime(Number.NaN)).toBe('00:00:00,000');
  });
});

describe('subtitlesText', () => {
  it('writes SRT: a number, the time span, the text with a named speaker first', () => {
    expect(subtitlesText(segments, 'srt')).toBe(
      '1\n00:00:00,000 --> 00:00:04,500\nAnna: Guten Morgen.\n\n2\n00:00:04,500 --> 00:00:09,250\nWillkommen.\n',
    );
  });

  it('leaves the speakers out when their names are off („Sprechernamen“)', () => {
    expect(subtitlesText(segments, 'srt', false)).toBe(
      '1\n00:00:00,000 --> 00:00:04,500\nGuten Morgen.\n\n2\n00:00:04,500 --> 00:00:09,250\nWillkommen.\n',
    );
  });

  it('writes WebVTT: the header, no numbers, dots in the times', () => {
    expect(subtitlesText(segments, 'vtt')).toBe(
      'WEBVTT\n\n00:00:00.000 --> 00:00:04.500\nAnna: Guten Morgen.\n\n00:00:04.500 --> 00:00:09.250\nWillkommen.\n',
    );
  });

  it('leaves out a segment without text and numbers the rest', () => {
    const text = subtitlesText(
      [
        { id: 0, start: 0, end: 1, text: '  ', speaker: null },
        { id: 1, start: 1, end: 2, text: 'Hallo', speaker: null },
      ],
      'srt',
    );
    expect(text).toBe('1\n00:00:01,000 --> 00:00:02,000\nHallo\n');
  });

  it('gives a segment that ends where it starts half a second', () => {
    expect(subtitlesText([{ id: 0, start: 2, end: 2, text: 'Ja', speaker: null }], 'srt')).toBe(
      '1\n00:00:02,000 --> 00:00:02,500\nJa\n',
    );
  });

  it('is only the header, or nothing, for no segments', () => {
    expect(subtitlesText([], 'srt')).toBe('');
    expect(subtitlesText([], 'vtt')).toBe('WEBVTT\n\n');
  });
});

describe('jsonText', () => {
  it('holds the file, its language and length, and the segments as they are', () => {
    const parsed = JSON.parse(jsonText({ filename: 'a.mp3', language: 'de', duration: 94 }, segments)) as unknown;
    expect(parsed).toEqual({
      filename: 'a.mp3',
      language: 'de',
      duration: 94,
      segments: [
        { id: 0, start: 0, end: 4.5, text: 'Guten Morgen.', speaker: 'Anna' },
        { id: 1, start: 4.5, end: 9.25, text: ' Willkommen. ', speaker: null },
      ],
    });
  });

  it('is indented and ends with a line break', () => {
    const text = jsonText({ filename: 'a.mp3', language: null, duration: null }, []);
    expect(text.startsWith('{\n  "filename"')).toBe(true);
    expect(text.endsWith('}\n')).toBe(true);
  });
});
