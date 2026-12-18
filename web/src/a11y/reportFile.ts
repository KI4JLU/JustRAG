/* The files the audit reads and writes: the committed baseline and the generated report.
 *
 * Node only, and free of browser or build tooling, so the page scan (a Node test) and the story
 * run (a Vitest browser run, whose commands execute in Node) share one copy.
 */
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  formatBaseline, mergeReport, parseBaseline, type A11yReport, type Baseline, type ScanKind, type ScanRun,
} from './report';

export const WEB_ROOT = fileURLToPath(new URL('../..', import.meta.url));
export const REPORT_PATH = path.join(WEB_ROOT, 'a11y-report.json');
export const BASELINE_PATH = path.join(WEB_ROOT, 'src/a11y/baseline.json');

export function readBaseline(): Baseline {
  return parseBaseline(readFileSync(BASELINE_PATH, 'utf8'));
}

export function writeBaseline(baseline: Baseline): void {
  writeFileSync(BASELINE_PATH, formatBaseline(baseline));
}

function readReport(): A11yReport | null {
  if (!existsSync(REPORT_PATH)) return null;
  try {
    return JSON.parse(readFileSync(REPORT_PATH, 'utf8')) as A11yReport;
  } catch {
    return null; // a half-written or old file is replaced, not repaired
  }
}

function gitCommit(): string | null {
  try {
    return execFileSync('git', ['rev-parse', '--short', 'HEAD'], { cwd: WEB_ROOT, encoding: 'utf8' }).trim();
  } catch {
    return null;
  }
}

/** Replaces the `kind` part of `a11y-report.json` with this run and keeps the rest. */
export function writeReport(
  kind: ScanKind, run: Omit<ScanRun, 'generatedAt' | 'commit'>,
): A11yReport {
  const report = mergeReport(readReport(), kind, { ...run, generatedAt: new Date().toISOString(), commit: gitCommit() });
  mkdirSync(path.dirname(REPORT_PATH), { recursive: true });
  writeFileSync(REPORT_PATH, `${JSON.stringify(report, null, 2)}\n`);
  return report;
}
