import { describe, it, expect } from 'vitest';
import {
  REPORT_VERSION, baselineFor, criteriaFromTags, describeRatchet, findingKey, findingsFromViolations,
  formatBaseline, mergeReport, parseBaseline, pruneBaseline, ratchet, seedBaseline, settleTarget,
  type A11yReport, type Baseline, type Finding,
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

describe('findingsFromViolations', () => {
  it('keeps rule, impact, criteria, node count and up to three selectors', () => {
    const violation = {
      id: 'color-contrast', impact: 'serious' as const, tags: ['wcag2aa', 'wcag143'], help: 'Contrast',
      nodes: [{ target: ['#a'] }, { target: ['iframe', '#b'] }, { target: ['#c'] }, { target: ['#d'] }],
    };
    expect(findingsFromViolations('story:x--y [dark]', [violation])).toEqual([{
      rule: 'color-contrast', target: 'story:x--y [dark]', impact: 'serious', wcag: ['1.4.3'], nodes: 4,
      help: 'Contrast', examples: ['#a', 'iframe #b', '#c'],
    }]);
  });
});

describe('baselineFor', () => {
  it('keeps the entries of exactly one target', () => {
    const b: Baseline = {
      version: REPORT_VERSION,
      known: ['a @ story:x--y [light]', 'a @ story:x--y [dark]', 'a @ story:x--yy [light]', 'a @ page:/ [light]'],
    };
    expect(baselineFor('story:x--y [light]', b).known).toEqual(['a @ story:x--y [light]']);
  });
});

describe('settleTarget', () => {
  const target = 'story:x--y [light]';
  const b: Baseline = {
    version: REPORT_VERSION,
    known: ['gone @ story:x--y [light]', 'kept @ story:x--y [light]', 'other @ story:z--z [light]', 'a @ page:/ [light]'],
  };
  const found = [finding('kept', target), finding('new', target)];

  // ORACLE: the ratchet's contract — added = found and not known, stale = known and not found,
  // and only for this target: another story's entry is not this story's business.
  it('check reports the story\'s own added and stale entries and leaves the baseline alone', () => {
    const { baseline, result } = settleTarget('check', target, found, b);
    expect(result).toEqual({ added: [`new @ ${target}`], stale: [`gone @ ${target}`] });
    expect(baseline).toBe(b);
  });

  it('prune drops the stale entries of the story and adds nothing', () => {
    const { baseline } = settleTarget('prune', target, found, b);
    expect(baseline.known).toEqual(['kept @ story:x--y [light]', 'other @ story:z--z [light]', 'a @ page:/ [light]']);
  });

  it('seed replaces the entries of the story with what was found and keeps every other target', () => {
    const { baseline, result } = settleTarget('seed', target, found, b);
    expect(baseline.known).toEqual([
      'a @ page:/ [light]', 'kept @ story:x--y [light]', 'new @ story:x--y [light]', 'other @ story:z--z [light]',
    ]);
    expect(result).toEqual({ added: [], stale: [] });
  });

  it('refuses a target of an unknown kind', () => {
    expect(() => settleTarget('check', 'widget:x', [], b)).toThrow(/unknown target kind/);
  });
});

describe('mergeReport', () => {
  const run = (findings: Finding[], scanned: string[]) => ({
    findings, scanned, axeVersion: '4.14.1', generatedAt: '2026-12-09T00:00:00Z', commit: 'abc1234',
  });
  const prev: A11yReport = {
    version: REPORT_VERSION, generatedAt: 'old', commit: null, axeVersion: '4.12.0',
    scanned: ['page:/ [light]', 'story:old--one [light]'],
    findings: [finding('label', 'page:/ [light]'), finding('region', 'story:old--one [light]')],
    unmocked: ['GET /api/x'],
  };

  it('replaces the targets of its kind and keeps the other kind as it was', () => {
    const next = mergeReport(prev, 'story', run([finding('a', 'story:new--two [dark]')], ['story:new--two [dark]']));
    expect(next.scanned).toEqual(['page:/ [light]', 'story:new--two [dark]']);
    expect(next.findings.map(findingKey)).toEqual(['label @ page:/ [light]', 'a @ story:new--two [dark]']);
    expect(next.unmocked).toEqual(['GET /api/x']);
    expect(next.axeVersion).toBe('4.14.1');
  });

  it('starts a report when there is none', () => {
    const next = mergeReport(null, 'page', run([], ['page:/ [light]']));
    expect(next.scanned).toEqual(['page:/ [light]']);
    expect(next.unmocked).toBeUndefined();
  });
});
