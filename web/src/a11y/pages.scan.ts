/* Page scan: axe over every route of the built app, in both colour schemes.
 *
 *   npm run test:a11y                     scan, write a11y-report.json, fail on a regression
 *   npm run a11y:baseline                 drop baseline entries whose violation is fixed
 *   A11Y_BASELINE=seed npm run test:a11y  rebuild the page entries from this run — only to seed a
 *                                         new route; the diff is the review of what was accepted
 *
 * A11Y_SCREENSHOTS=<dir> also saves one screenshot per scanned target, for looking at what was scanned.
 *
 * Rules: WCAG 2.1 A and AA only. axe's `best-practice` rules are not part of
 * the claim in the accessibility statement and are not run here.
 */
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import type { Browser } from 'playwright';
import {
  launchBrowser, newScanContext, scanPage, serveApp, type App, type Theme,
} from './harness';
import { describeRatchet, pruneBaseline, ratchet, seedBaseline, type Finding } from './report';
import { readBaseline, writeBaseline, writeReport } from './reportFile';
import { PAGE_TARGETS } from './scanTargets';

const THEMES: Theme[] = ['light', 'dark'];

const findings: Finding[] = [];
const scanned: string[] = [];
const unmocked = new Set<string>();
let axeVersion = '';
let app: App;
let browser: Browser;

beforeAll(async () => {
  app = await serveApp();
  browser = await launchBrowser();
});

afterAll(async () => {
  await browser?.close();
  await app?.close();
});

describe('page scan', () => {
  for (const theme of THEMES) {
    for (const target of PAGE_TARGETS) {
      const id = `page:${target.name} [${theme}]`;
      it(`scans ${id}`, async () => {
        const { context, mock } = await newScanContext(browser, { theme, user: target.user });
        try {
          const page = await context.newPage();
          await page.goto(`${app.url}${target.path}`);
          await page.locator(target.ready).first().waitFor({ state: 'visible' });
          const result = await scanPage(page, id);
          const shots = process.env.A11Y_SCREENSHOTS;
          if (shots) {
            mkdirSync(shots, { recursive: true });
            await page.screenshot({ path: path.join(shots, `${id.replace(/[^\w[\]-]+/g, '_')}.png`) });
          }
          axeVersion = result.axeVersion;
          findings.push(...result.findings);
          scanned.push(id);
          mock.unmocked.forEach((u) => unmocked.add(u));
        } finally {
          await context.close();
        }
      });
    }
  }

  it('has no new violations and no stale baseline entries', () => {
    writeReport('page', { scanned, findings, axeVersion, unmocked: [...unmocked] });
    expect(scanned.length).toBe(THEMES.length * PAGE_TARGETS.length);

    const baseline = readBaseline();
    const mode = process.env.A11Y_BASELINE;
    if (mode === 'seed') return writeBaseline(seedBaseline('page', findings, baseline));
    if (mode === 'prune') return writeBaseline(pruneBaseline('page', findings, baseline));

    const result = ratchet('page', findings, baseline);
    expect(describeRatchet(result), 'accessibility ratchet').toBe('');
  });
});
