import { describe, it, expect } from 'vitest';
import {
  REPORT_VERSION, criteriaFromTags, describeRatchet, findingKey, formatBaseline, parseBaseline,
  pruneBaseline, ratchet, seedBaseline, type Baseline, type Finding,
} from './report';

function finding(rule: string, target: string): Finding {
  return { rule, target, impact: 'serious', wcag: ['1.4.3'], nodes: 1, help: rule, examples: [] };
}

const baseline: Baseline = {
  version: REPORT_VERSION,
  known: ['color-contrast @ page:/ [light]', 'label @ page:/files [dark]', 'region @ story:Pages/Login [light]'],
};

describe('criteriaFromTags', () => {
  // ORACLE: axe's tag scheme — `wcag` + one digit per level of the criterion number;
  // `wcag2aa` / `wcag21aa` name the conformance level, not a criterion.
  it('maps criterion tags and drops level and other tags', () => {
    expect(criteriaFromTags(['cat.color', 'wcag2aa', 'wcag143', 'wcag21aa', 'wcag1410'])).toEqual(['1.4.10', '1.4.3']);
  });
});

describe('ratchet', () => {
  it('passes when the findings are exactly the baseline of that kind', () => {
    const findings = [finding('color-contrast', 'page:/ [light]'), finding('label', 'page:/files [dark]')];
    expect(ratchet('page', findings, baseline)).toEqual({ added: [], stale: [] });
  });

  it('reports a violation that is not on the baseline as added', () => {
    const findings = [
      finding('color-contrast', 'page:/ [light]'), finding('label', 'page:/files [dark]'),
      finding('image-alt', 'page:/shared [light]'),
    ];
    expect(ratchet('page', findings, baseline).added).toEqual(['image-alt @ page:/shared [light]']);
  });

  it('reports a baseline entry whose violation is gone as stale', () => {
    expect(ratchet('page', [finding('label', 'page:/files [dark]')], baseline).stale)
      .toEqual(['color-contrast @ page:/ [light]']);
  });

  it('leaves the other kind\'s baseline entries alone', () => {
    // The story entry is not stale just because a page run did not see it.
    expect(ratchet('page', [], baseline).stale).not.toContain('region @ story:Pages/Login [light]');
  });
});

describe('baseline editing', () => {
  it('prune drops stale entries and never adds one', () => {
    const findings = [finding('label', 'page:/files [dark]'), finding('image-alt', 'page:/shared [light]')];
    const pruned = pruneBaseline('page', findings, baseline);
    expect(pruned.known).toEqual(['label @ page:/files [dark]', 'region @ story:Pages/Login [light]']);
  });

  it('seed rebuilds one kind and keeps the other', () => {
    const seeded = seedBaseline('page', [finding('image-alt', 'page:/shared [light]')], baseline);
    expect(seeded.known).toEqual(['image-alt @ page:/shared [light]', 'region @ story:Pages/Login [light]']);
  });

  it('round-trips through the file format, sorted', () => {
    const text = formatBaseline({ version: REPORT_VERSION, known: ['b @ page:/', 'a @ page:/'] });
    expect(parseBaseline(text).known).toEqual(['a @ page:/', 'b @ page:/']);
    expect(text.endsWith('\n')).toBe(true);
  });

  it('refuses a file of another format', () => {
    expect(() => parseBaseline('{"version":99,"known":[]}')).toThrow(/unsupported/);
  });
});

describe('describeRatchet', () => {
  it('names both halves and the command that fixes the second', () => {
    const text = describeRatchet({ added: ['x @ page:/'], stale: ['y @ page:/'] });
    expect(text).toContain('+ x @ page:/');
    expect(text).toContain('- y @ page:/');
    expect(text).toContain('npm run a11y:baseline');
  });

  it('is empty for a clean run', () => {
    expect(describeRatchet({ added: [], stale: [] })).toBe('');
  });
});

describe('findingKey', () => {
  it('is rule and target', () => {
    expect(findingKey(finding('label', 'page:/ [light]'))).toBe('label @ page:/ [light]');
  });
});
