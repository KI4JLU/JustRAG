import { describe, expect, it } from 'vitest';
import {
  blockAt,
  buildBlocks,
  defaultSpeakerColor,
  formatTimestamp,
  joinTexts,
  needsSpace,
  nextSpeakerColor,
  speakerColor,
} from './blocks';
import type { Segment } from './types';

function seg(id: number, start: number, end: number, text: string, speaker: string | null = null): Segment {
  return { id, start, end, text, speaker };
}

// ORACLES: hand-written segments and the numbers they must come to; the rules of the Campus
// requirements (T-25): one named speaker per block, segments without one cut after a pause over
// 3 seconds or a stretch over 45 seconds.
describe('buildBlocks', () => {
  it('groups consecutive segments of one speaker and splits where the speaker changes', () => {
    const blocks = buildBlocks([
      seg(0, 0, 4, 'Guten Morgen.', 'Anna'),
      seg(1, 4, 8, 'Schön, dass ihr da seid.', 'Anna'),
      seg(2, 8, 12, 'Danke.', 'Ben'),
      seg(3, 12, 15, 'Gern.', 'Anna'),
    ]);
    expect(blocks.map((block) => [block.speaker, block.start, block.end, block.segmentIndices])).toEqual([
      ['Anna', 0, 8, [0, 1]],
      ['Ben', 8, 12, [2]],
      ['Anna', 12, 15, [3]],
    ]);
    expect(blocks[0]?.text).toBe('Guten Morgen. Schön, dass ihr da seid.');
  });

  it('numbers speakers by their first appearance, the same for all their blocks', () => {
    const blocks = buildBlocks([
      seg(0, 0, 2, 'a', 'Anna'),
      seg(1, 2, 4, 'b', 'Ben'),
      seg(2, 4, 6, 'c', 'Anna'),
    ]);
    expect(blocks.map((block) => block.speakerIndex)).toEqual([0, 1, 0]);
  });

  it('keeps segments without a speaker together until a pause over three seconds', () => {
    const blocks = buildBlocks([
      seg(0, 0, 2, 'Eins.'),
      seg(1, 2, 4, 'Zwei.'),
      // A pause of exactly 3 seconds is not over 3: still the same block.
      seg(2, 7, 9, 'Drei.'),
      // 4 seconds of silence: a new stretch.
      seg(3, 13, 15, 'Vier.'),
    ]);
    expect(blocks.map((block) => [block.unknown, block.segmentIndices])).toEqual([
      [1, [0, 1, 2]],
      [2, [3]],
    ]);
    // Every stretch without a speaker is a speaker of its own.
    expect(blocks.map((block) => block.speakerIndex)).toEqual([0, 1]);
  });

  it('cuts a stretch without a speaker that lasts more than 45 seconds', () => {
    const segments = Array.from({ length: 12 }, (_, index) => seg(index, index * 5, index * 5 + 5, `s${index}`));
    const blocks = buildBlocks(segments);
    // Segments start every 5 s: the 11th (start 50) is more than 45 s after the first.
    expect(blocks.map((block) => block.segmentIndices.length)).toEqual([10, 2]);
  });

  it('treats a blank speaker as none and gives an empty list no blocks', () => {
    expect(buildBlocks([seg(0, 0, 2, 'x', '  ')])[0]?.unknown).toBe(1);
    expect(buildBlocks([])).toEqual([]);
  });
});

describe('joinTexts', () => {
  it('adds a space between texts that have none, but not before punctuation', () => {
    expect(joinTexts(['  Hallo', 'Welt', '.'])).toBe('Hallo Welt.');
    expect(joinTexts(['Hallo ', 'Welt'])).toBe('Hallo Welt');
  });
});

describe('needsSpace', () => {
  it('is false when a space is there or the next text is punctuation', () => {
    expect(needsSpace('a', 'b')).toBe(true);
    expect(needsSpace('a ', 'b')).toBe(false);
    expect(needsSpace('a', ' b')).toBe(false);
    expect(needsSpace('a', ',')).toBe(false);
  });
});

describe('formatTimestamp', () => {
  it('is hh:mm:ss, and zero for anything that is no time', () => {
    expect(formatTimestamp(65)).toBe('00:01:05');
    expect(formatTimestamp(3725)).toBe('01:02:05');
    expect(formatTimestamp(-4)).toBe('00:00:00');
    expect(formatTimestamp(Number.NaN)).toBe('00:00:00');
  });
});

describe('blockAt', () => {
  const blocks = buildBlocks([seg(0, 0, 4, 'a', 'Anna'), seg(1, 4, 8, 'b', 'Ben')]);
  it('finds the block that holds a time, the end excluded', () => {
    expect(blockAt(blocks, 0)).toBe(0);
    expect(blockAt(blocks, 3.9)).toBe(0);
    expect(blockAt(blocks, 4)).toBe(1);
    expect(blockAt(blocks, 8)).toBe(-1);
  });
});

describe('speakerColor', () => {
  it('goes through the nine categorical tokens in its own order, the calmer first, the brand blue last, then again', () => {
    // ORACLE: blue, teal, purple, orange, green, pink, sky blue, yellow, cyan, then the brand blue.
    const order = [6, 2, 8, 4, 3, 1, 7, 5, 9];
    expect(order.map((_, index) => speakerColor(index))).toEqual(
      order.map((category) => `var(--color-category-${category})`),
    );
    expect(speakerColor(9)).toBe('var(--color-speaker-brand)');
    expect(speakerColor(10)).toBe(speakerColor(0));
  });

  it('gives every colour once, and the first speaker is not pink', () => {
    const tokens = new Set(Array.from({ length: 10 }, (_, index) => speakerColor(index)));
    expect(tokens.size).toBe(10);
    expect(speakerColor(0)).not.toBe('var(--color-category-1)');
  });

  it('takes the colour picked for a speaker, and its default for anything the palette does not know', () => {
    expect(speakerColor(0, 'category-1')).toBe('var(--color-category-1)');
    expect(speakerColor(0, 'brand')).toBe('var(--color-speaker-brand)');
    for (const own of [undefined, '', 'category-10', '#ff0000', 3]) expect(speakerColor(1, own)).toBe('var(--color-category-2)');
  });
});

describe('defaultSpeakerColor and nextSpeakerColor', () => {
  it('give the n-th speaker its colour by the order, as a key', () => {
    expect(defaultSpeakerColor(0)).toBe('category-6');
    expect(defaultSpeakerColor(9)).toBe('brand');
    expect(defaultSpeakerColor(10)).toBe('category-6');
  });

  it('give a new voice the first colour none of the others has', () => {
    expect(nextSpeakerColor([])).toBe('category-6');
    expect(nextSpeakerColor(['category-6', 'category-8'])).toBe('category-2');
    const all = Array.from({ length: 10 }, (_, index) => defaultSpeakerColor(index));
    expect(nextSpeakerColor(all)).toBe('category-6');
  });
});
