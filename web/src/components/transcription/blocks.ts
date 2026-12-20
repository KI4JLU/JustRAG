import { isSpeakerColor, speakerColorVar, type SpeakerColor } from '@ki4jlu/design-system';
import type { Segment } from './types';

/*
 * Speaker blocks, after JLU Campus (kiChat's `formatTranscriptionWithSpeakers`): consecutive
 * segments of one named speaker form a block. Segments without a speaker continue the block before
 * them until a pause of more than three seconds or a block longer than 45 seconds; each such stretch
 * is a speaker of its own, "Unbekannt 1", "Unbekannt 2", … (shown localised).
 */

/** Seconds of silence after which segments without a speaker start a new block. */
export const UNKNOWN_SPEAKER_GAP_SECONDS = 3;
/** Seconds after which a block of segments without a speaker is cut. */
export const UNKNOWN_SPEAKER_SPAN_SECONDS = 45;

/**
 * The design system's speaker colours (`SPEAKER_COLORS`: the categorical ones and the brand blue) in
 * the order speakers are given them when nobody picked one: the calmer, well apart ones first (blue,
 * teal, purple, orange, green), the pink, the ones close to an earlier colour or pale (sky blue,
 * yellow, cyan), and the brand blue last. In the palette's own order the first speaker would always
 * be pink.
 */
const SPEAKER_COLOR_ORDER: readonly SpeakerColor[] = [
  'category-6',
  'category-2',
  'category-8',
  'category-4',
  'category-3',
  'category-1',
  'category-7',
  'category-5',
  'category-9',
  'brand',
];

export const SPEAKER_COLOR_COUNT = SPEAKER_COLOR_ORDER.length;

/** The colour the n-th speaker (from 0) has when nobody picked one. */
export function defaultSpeakerColor(index: number): SpeakerColor {
  return SPEAKER_COLOR_ORDER[index % SPEAKER_COLOR_COUNT] ?? 'category-6';
}

/** The first colour of the order that none of `used` has; once all are taken, the n-th one again. */
export function nextSpeakerColor(used: readonly (SpeakerColor | undefined)[]): SpeakerColor {
  return SPEAKER_COLOR_ORDER.find((color) => !used.includes(color)) ?? defaultSpeakerColor(used.length);
}

/**
 * The colour of the n-th speaker (from 0), as a token the canvas and the CSS both resolve: the one
 * picked for it (`own`, as the server keeps it) when that is one of the palette's, else its default.
 */
export function speakerColor(index: number, own?: unknown): string {
  return speakerColorVar(isSpeakerColor(own) ? own : defaultSpeakerColor(index));
}

export interface SpeakerBlock {
  index: number;
  /** The speaker's name; `null` for a stretch without one (see `unknown`). */
  speaker: string | null;
  /** `n` of "Unbekannt n" for a stretch without a speaker, else `null`. */
  unknown: number | null;
  /** The speaker's place by order of appearance, from 0: the same for all blocks of one speaker. */
  speakerIndex: number;
  start: number;
  end: number;
  /** Indices into the segment list, ascending. */
  segmentIndices: number[];
  /** The block's text, its segments joined. */
  text: string;
}

/** Whether a space goes between two texts: neither side has one and the second is no punctuation. */
export function needsSpace(before: string, after: string): boolean {
  return !before.endsWith(' ') && !after.startsWith(' ') && !/^[.,!?:;]/.test(after.trim());
}

/** The texts of one block joined: the first without leading blanks. */
export function joinTexts(texts: readonly string[]): string {
  let joined = '';
  texts.forEach((text, index) => {
    if (index === 0) {
      joined = text.trimStart();
      return;
    }
    if (needsSpace(joined, text)) joined += ' ';
    joined += text;
  });
  return joined;
}

/** `hh:mm:ss`, the timestamp of a block (`[00:01:05]`). */
export function formatTimestamp(seconds: number): string {
  const value = Number.isFinite(seconds) && seconds > 0 ? seconds : 0;
  const hours = String(Math.floor(value / 3600)).padStart(2, '0');
  const minutes = String(Math.floor((value % 3600) / 60)).padStart(2, '0');
  const rest = String(Math.floor(value % 60)).padStart(2, '0');
  return `${hours}:${minutes}:${rest}`;
}

/** Groups the segments into speaker blocks, speakers numbered by their first appearance. */
export function buildBlocks(segments: readonly Segment[]): SpeakerBlock[] {
  const blocks: SpeakerBlock[] = [];
  const speakerIndexes = new Map<string, number>();
  let current: Omit<SpeakerBlock, 'text'> | null = null;
  let texts: string[] = [];
  let unknownCounter = 1;
  let lastEnd = 0;

  const finish = (): void => {
    if (current) blocks.push({ ...current, text: joinTexts(texts) });
  };

  segments.forEach((segment, index) => {
    const named = segment.speaker?.trim() ? segment.speaker : null;
    const pause = segment.start - lastEnd;
    const change = named
      ? current !== null && current.speaker !== named
      : index > 0 &&
        (pause > UNKNOWN_SPEAKER_GAP_SECONDS ||
          segment.start - (current ? current.start : 0) > UNKNOWN_SPEAKER_SPAN_SECONDS);

    if (index === 0 || change || !current) {
      finish();
      const unknown = named ? null : unknownCounter++;
      const key = named ?? `\u0000unknown-${unknown}`;
      if (!speakerIndexes.has(key)) speakerIndexes.set(key, speakerIndexes.size);
      current = {
        index: blocks.length,
        speaker: named,
        unknown,
        speakerIndex: speakerIndexes.get(key) ?? 0,
        start: segment.start,
        end: segment.end,
        segmentIndices: [index],
      };
      texts = [segment.text];
    } else {
      current.segmentIndices.push(index);
      current.end = segment.end;
      texts.push(segment.text);
    }
    lastEnd = segment.end;
  });
  finish();
  return blocks;
}

/** The element id of a block, so the player's position can scroll to it. */
export function blockElementId(index: number): string {
  return `transcription-block-${index}`;
}

/** A file's name as a title: without its extension (a name with none, or a blank one, is kept). */
export function blockTitle(filename: string): string {
  const dot = filename.lastIndexOf('.');
  return (dot > 0 ? filename.slice(0, dot) : filename).trim() || filename;
}

/** The block playing at a time: the first whose span holds it, else -1. */
export function blockAt(blocks: readonly SpeakerBlock[], time: number): number {
  return blocks.findIndex((block) => time >= block.start && time < block.end);
}
