/* The story run's side of the ratchet, in Node.
 *
 * Every story is rendered in a browser (the `storybook` Vitest projects), and Storybook's a11y addon
 * runs axe on it there. `.storybook/a11yRatchet.setup.ts` sends each story's violations here, as a Vitest
 * browser command, and this file does what the page scan does for pages: it writes the story part of
 * `a11y-report.json` and compares the story against `baseline.json`.
 *
 * The comparison is per story: a story is a separate test, so it can fail on its own. A run therefore
 * cannot see baseline entries of a story that was renamed or deleted; those are removed by hand.
 */
import type { BrowserCommand } from 'vitest/node';
import {
  describeRatchet, findingsFromViolations, settleTarget, type AxeViolation, type BaselineMode, type Finding,
} from './report';
import { readBaseline, writeBaseline, writeReport } from './reportFile';

export interface StoryScan {
  /** `story:<id> [light|dark]` */
  target: string;
  violations: AxeViolation[];
  axeVersion: string;
}

const scanned = new Map<string, Finding[]>();

function baselineMode(): BaselineMode {
  const mode = process.env.A11Y_BASELINE ?? 'check';
  if (mode !== 'check' && mode !== 'prune' && mode !== 'seed') {
    throw new Error(`A11Y_BASELINE must be "seed" or "prune", got "${mode}"`);
  }
  return mode;
}

/** Returns what the ratchet objects to, as a message; an empty string means the story passes. */
export const a11yStory: BrowserCommand<[StoryScan]> = (_context, scan) => {
  const findings = findingsFromViolations(scan.target, scan.violations);
  scanned.set(scan.target, findings);
  writeReport('story', { scanned: [...scanned.keys()], findings: [...scanned.values()].flat(), axeVersion: scan.axeVersion });

  const mode = baselineMode();
  const { baseline, result } = settleTarget(mode, scan.target, findings, readBaseline());
  if (mode !== 'check') writeBaseline(baseline);
  return describeRatchet(result);
};
