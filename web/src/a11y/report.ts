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
  /** API requests the page scan's mock did not know (page scan only). */
  unmocked?: string[];
}

/** WCAG 2.1 A and AA — the level the accessibility statement claims (BITV 2.0 / EN 301 549). Every scan runs exactly these tags. */
export const WCAG_TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'];

/** The parts of an axe violation the report keeps. Structural, so the page scan and the story run both fit it. */
export interface AxeViolation {
  id: string;
  impact?: Finding['impact'] | undefined;
  tags: string[];
  help: string;
  nodes: { target: unknown }[];
}

/** axe violations of one target as findings. */
export function findingsFromViolations(target: string, violations: readonly AxeViolation[]): Finding[] {
  return violations.map((v) => ({
    rule: v.id,
    target,
    impact: v.impact ?? null,
    wcag: criteriaFromTags(v.tags),
    nodes: v.nodes.length,
    help: v.help,
    examples: v.nodes.slice(0, 3).map((n) => (Array.isArray(n.target) ? n.target.join(' ') : String(n.target))),
  }));
}

export interface ScanRun {
  scanned: string[];
  findings: Finding[];
  axeVersion: string;
  generatedAt: string;
  commit: string | null;
  unmocked?: string[];
}

/** The report with every target of `kind` replaced by this run's. The other kinds stay as the last run left them. */
export function mergeReport(prev: A11yReport | null, kind: ScanKind, run: ScanRun): A11yReport {
  const keep = <T>(items: readonly T[], target: (item: T) => string) =>
    items.filter((i) => targetKind(target(i)) !== kind);
  const unmocked = run.unmocked ?? prev?.unmocked;
  return {
    version: REPORT_VERSION,
    generatedAt: run.generatedAt,
    commit: run.commit,
    axeVersion: run.axeVersion,
    scanned: [...keep(prev?.scanned ?? [], (t) => t), ...run.scanned].sort(),
    findings: [...keep(prev?.findings ?? [], (f) => f.target), ...run.findings]
      .sort((a, b) => (a.target + a.rule).localeCompare(b.target + b.rule)),
    ...(unmocked ? { unmocked: [...unmocked].sort() } : {}),
  };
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

export type BaselineMode = 'check' | 'prune' | 'seed';

/** The baseline entries of one target. */
export function baselineFor(target: string, baseline: Baseline): Baseline {
  const suffix = ` @ ${target}`;
  return { version: REPORT_VERSION, known: baseline.known.filter((k) => k.endsWith(suffix)) };
}

/**
 * One target against the baseline, for a scan that reports target by target (a story).
 * `check` leaves the baseline alone. `prune` drops this target's stale entries and
 * `seed` replaces its entries with what was found; both leave `result` empty.
 */
export function settleTarget(
  mode: BaselineMode, target: string, findings: readonly Finding[], baseline: Baseline,
): { baseline: Baseline; result: RatchetResult } {
  const kind = targetKind(target);
  if (!kind) throw new Error(`a11y: unknown target kind: ${target}`);
  const result = ratchet(kind, findings, baselineFor(target, baseline));
  const none: RatchetResult = { added: [], stale: [] };
  if (mode === 'prune') {
    const drop = new Set(result.stale);
    return { baseline: { version: REPORT_VERSION, known: baseline.known.filter((k) => !drop.has(k)) }, result: none };
  }
  if (mode === 'seed') {
    const own = new Set(baselineFor(target, baseline).known);
    const known = [...baseline.known.filter((k) => !own.has(k)), ...findings.map(findingKey)];
    return { baseline: { version: REPORT_VERSION, known: [...new Set(known)].sort() }, result: none };
  }
  return { baseline, result };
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
