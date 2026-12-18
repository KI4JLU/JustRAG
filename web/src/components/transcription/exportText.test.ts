import { describe, expect, it } from 'vitest';
import { buildBlocks } from './blocks';
import { fileNameWith, transcriptText } from './exportText';
import type { Segment } from './types';

const segments: Segment[] = [
  { id: 0, start: 0, end: 4, text: 'Guten Morgen.', speaker: 'Anna' },
  { id: 1, start: 4, end: 8, text: 'Willkommen.', speaker: 'Anna' },
  { id: 2, start: 65, end: 70, text: 'Danke.', speaker: 'Ben' },
];

// ORACLES: the texts written out by hand.
describe('transcriptText', () => {
  it('is one paragraph per speaker block with its start time and speaker', () => {
    const blocks = buildBlocks(segments);
    expect(transcriptText(blocks, (block) => block.speaker ?? '?')).toBe(
      '[00:00:00] Anna: Guten Morgen. Willkommen.\n\n[00:01:05] Ben: Danke.\n',
    );
  });

  it('is empty for no blocks', () => {
    expect(transcriptText([], () => '')).toBe('');
  });
});

describe('fileNameWith', () => {
  it('swaps the audio extension for .txt', () => {
    expect(fileNameWith('Sitzung.mp3', 'txt')).toBe('Sitzung.txt');
    expect(fileNameWith('a.b.wav', 'txt')).toBe('a.b.txt');
  });

  it('keeps a name without an extension and falls back for a blank one', () => {
    expect(fileNameWith('Aufnahme', 'txt')).toBe('Aufnahme.txt');
    expect(fileNameWith('.mp3', 'txt')).toBe('.mp3.txt');
    expect(fileNameWith('  ', 'txt')).toBe('transkription.txt');
  });
});
