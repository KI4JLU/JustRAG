import { describe, expect, it } from 'vitest';
import { buildBlocks } from './blocks';
import { DEFAULT_FORMAT, PRESETS, formatBlocks, formattedMarkdown, formattedText, presetOf, readFormat, type TranscriptFormat } from './transcriptFormat';
import type { Segment } from './types';

const segments: Segment[] = [
  { id: 0, start: 0, end: 4, text: 'Guten Morgen.', speaker: 'Anna' },
  { id: 1, start: 4, end: 8, text: 'Willkommen.', speaker: 'Anna' },
  { id: 2, start: 65, end: 70, text: 'Danke.', speaker: 'Ben' },
  { id: 3, start: 72, end: 75, text: 'Gern.', speaker: 'Anna' },
];
const blocks = buildBlocks(segments);
const name = (block: (typeof blocks)[number]) => block.speaker ?? '?';
const anonymous = (n: number) => `Sprecher ${n}`;
const text = (format: TranscriptFormat) => formattedText(formatBlocks(blocks, format, name, anonymous));

// ORACLES: ki-chat's `exportToVerlauf` (ExportManager.js) and the texts written out by hand.
describe('formattedText', () => {
  it('heads each block with its time and speaker in the default formatting', () => {
    expect(text(DEFAULT_FORMAT)).toBe('[00:00:00] Anna:\nGuten Morgen. Willkommen.\n\n[00:01:05] Ben:\nDanke.\n\n[00:01:12] Anna:\nGern.\n');
  });

  it('follows the presets: names only, times only, neither', () => {
    expect(text({ ...PRESETS.reading, hidden: [] })).toMatch(/^Anna:\nGuten Morgen\. Willkommen\.\n\nBen:\nDanke\./);
    expect(text({ ...PRESETS.timecodes, hidden: [] })).toMatch(/^\[00:00:00\]:\nGuten Morgen/);
    expect(text({ ...PRESETS.plain, hidden: [] })).toBe('Guten Morgen. Willkommen.\n\nDanke.\n\nGern.\n');
  });

  it('groups by speaker, each statement with its own time, in the order the speakers first speak', () => {
    expect(text({ ...DEFAULT_FORMAT, order: 'speaker' })).toBe(
      'Anna:\n[00:00:00] Guten Morgen. Willkommen.\n[00:01:12] Gern.\n\nBen:\n[00:01:05] Danke.\n',
    );
  });

  it('anonymises by first appearance among the speakers shown, and leaves hidden ones out', () => {
    expect(text({ ...DEFAULT_FORMAT, anonymize: true, hidden: ['Anna'] })).toBe('[00:01:05] Sprecher 1:\nDanke.\n');
    expect(text({ ...DEFAULT_FORMAT, hidden: ['Anna', 'Ben'] })).toBe('');
  });
});

describe('formattedMarkdown', () => {
  it('puts the name in bold beside the time under the title', () => {
    expect(formattedMarkdown('Sitzung', formatBlocks(blocks, DEFAULT_FORMAT, name, anonymous))).toMatch(
      /^# Sitzung\n\n\*\*Anna\*\* \[00:00:00\]\n\nGuten Morgen\. Willkommen\./,
    );
  });
});

describe('presetOf and readFormat', () => {
  it('names the preset a format is, and none once a switch or a hidden speaker changes it', () => {
    expect(presetOf(DEFAULT_FORMAT)).toBe('dialog');
    expect(presetOf({ ...PRESETS.bySpeaker, hidden: [] })).toBe('bySpeaker');
    expect(presetOf({ ...DEFAULT_FORMAT, anonymize: true })).toBeNull();
    expect(presetOf({ ...DEFAULT_FORMAT, hidden: ['Ben'] })).toBeNull();
  });

  it('reads a stored format, taking the default for anything missing or broken', () => {
    expect(readFormat(null)).toEqual(DEFAULT_FORMAT);
    expect(readFormat({ timestamps: false, order: 'speaker', hidden: ['Ben', 3] })).toEqual({
      ...DEFAULT_FORMAT,
      timestamps: false,
      order: 'speaker',
      hidden: ['Ben'],
    });
  });
});
