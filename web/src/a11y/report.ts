/* The accessibility audit's result format and its ratchet.
 *
 * Everything here is pure (no browser, no file system) so it runs in the unit
 * project. The scans in this folder produce `Finding`s; this module turns them
 * into `a11y-report.json` and decides, against the committed baseline, whether
 * a run is allowed to pass.
 *
 * THE RATCHET. `baseline.json` lists the violations that exist today, as keys.
 * A run fails when it finds a violation that is not on the list (a regression)
 * and also when the list names one that is gone (so a fix has to take its
 * entry with it). The list can therefore only shrink on its own; growing it is
 * a hand edit that shows up in review, like `eslint-suppressions.json`.
 * The key is rule + target and not a node count, so an unrelated edit to a
 * page that happens to change how many nodes a known violation hits does not
 * touch the baseline.
 */

export const REPORT_VERSION = 1;

/** What was scanned. A page is a real route of the built app, in one colour scheme. */
export type ScanKind = 'page' | 'story';

export interface Finding {
  /** axe rule id, e.g. `color-contrast`. */
  rule: string;
  /** What was scanned, e.g. `page:/shared [dark]`. Starts with the kind. */
  target: string;
  /** axe impact, when it reports one. */
  impact: 'minor' | 'moderate' | 'serious' | 'critical' | null;
  /** WCAG success criteria the rule maps to, e.g. `1.4.3`. */
  wcag: string[];
  /** How many nodes the rule hit on the target. */
  nodes: number;
  /** axe's one-line description of the rule. */
  help: string;
  /** CSS selectors of the first few nodes, to find the element. Not part of the baseline key. */
  examples: string[];
}

export interface A11yReport {
  version: typeof REPORT_VERSION;
  generatedAt: string;
  commit: string | null;
  axeVersion: string;
  /** Every target that was scanned, with or without findings. */
  scanned: string[];
  findings: Finding[];
}

export interface Baseline {
  version: typeof REPORT_VERSION;
  /** Finding keys, sorted. */
  known: string[];
}

/** `wcag143` → `1.4.3`; level tags (`wcag2aa`, `wcag21aa`) and other tags → undefined. */
function criterionFromTag(tag: string): string | undefined {
  const m = /^wcag(\d)(\d)(\d+)$/.exec(tag);
  return m ? `${m[1]}.${m[2]}.${m[3]}` : undefined;
}

export function criteriaFromTags(tags: readonly string[]): string[] {
  return tags.flatMap((t) => criterionFromTag(t) ?? []).sort();
}

export function findingKey(f: Pick<Finding, 'rule' | 'target'>): string {
  return `${f.rule} @ ${f.target}`;
}

export function targetKind(target: string): ScanKind | undefined {
  if (target.startsWith('page:')) return 'page';
  if (target.startsWith('story:')) return 'story';
  return undefined;
}

export interface RatchetResult {
  /** Violations not on the baseline: regressions. */
  added: string[];
  /** Baseline entries whose violation is gone: remove them. */
  stale: string[];
}

/** Compares one kind of scan against the baseline; entries of other kinds are not this run's business. */
export function ratchet(kind: ScanKind, findings: readonly Finding[], baseline: Baseline): RatchetResult {
  const current = new Set(findings.map(findingKey));
  const known = new Set(baseline.known);
  const added = [...current].filter((k) => !known.has(k)).sort();
  const stale = baseline.known.filter((k) => keyKind(k) === kind && !current.has(k)).sort();
  return { added, stale };
}

function keyKind(key: string): ScanKind | undefined {
  return targetKind(key.slice(key.indexOf(' @ ') + 3));
}

/** The baseline without its stale entries. Never adds one. */
export function pruneBaseline(kind: ScanKind, findings: readonly Finding[], baseline: Baseline): Baseline {
  const { stale } = ratchet(kind, findings, baseline);
  const drop = new Set(stale);
  return { version: REPORT_VERSION, known: baseline.known.filter((k) => !drop.has(k)) };
}

/** The baseline for this kind rebuilt from the findings, keeping the other kinds. Only for seeding. */
export function seedBaseline(kind: ScanKind, findings: readonly Finding[], baseline: Baseline): Baseline {
  const keep = baseline.known.filter((k) => keyKind(k) !== kind);
  const known = [...new Set([...keep, ...findings.map(findingKey)])].sort();
  return { version: REPORT_VERSION, known };
}

export function parseBaseline(text: string): Baseline {
  const data = JSON.parse(text) as Partial<Baseline>;
  if (data.version !== REPORT_VERSION || !Array.isArray(data.known)) {
    throw new Error('a11y baseline: unsupported format');
  }
  return { version: REPORT_VERSION, known: [...data.known].sort() };
}

export function formatBaseline(baseline: Baseline): string {
  return `${JSON.stringify({ version: baseline.version, known: [...baseline.known].sort() }, null, 2)}\n`;
}

/** A message for a failed ratchet, with the way out for each half. */
export function describeRatchet(result: RatchetResult): string {
  const lines: string[] = [];
  if (result.added.length > 0) {
    lines.push(
      'New accessibility violations (fix them; do not add them to the baseline):',
      ...result.added.map((k) => `  + ${k}`),
    );
  }
  if (result.stale.length > 0) {
    lines.push(
      'Fixed violations still on the baseline (run `npm run a11y:baseline` to drop them):',
      ...result.stale.map((k) => `  - ${k}`),
    );
  }
  return lines.join('\n');
}
