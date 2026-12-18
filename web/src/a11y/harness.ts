/* Browser plumbing for the scans: the built app, a mocked API, an axe run.
 *
 * Node-side code (the `a11y` vitest project, environment `node`). It uses the
 * `playwright` library directly rather than `@playwright/test`, so the scans
 * run under the one test runner the web app already has (vitest) and share its
 * reporter, filters and CI install of Chromium.
 */
import path from 'node:path';
import { build, preview, type PreviewServer } from 'vite';
import { chromium, type Browser, type BrowserContext, type Page } from 'playwright';
import AxeBuilder from '@axe-core/playwright';
import { createMock, USER, type Mock } from './fixtures';
import { WCAG_TAGS, findingsFromViolations, type Finding } from './report';
import { WEB_ROOT } from './reportFile';
import type { User } from '../types';

export const DIST = path.join(WEB_ROOT, 'node_modules/.cache/a11y-dist');

/** A fresh production build, so a scan can never read a stale one. Called once, from the project's global setup. */
export async function buildApp(): Promise<void> {
  // A11Y_UNMINIFIED=1 keeps names readable in stack traces when a page fails to render.
  const minify = process.env.A11Y_UNMINIFIED ? false : undefined;
  await build({ root: WEB_ROOT, logLevel: 'warn', build: { outDir: DIST, emptyOutDir: true, minify } });
}

export interface App {
  url: string;
  close(): Promise<void>;
}

/** Serves the build like production does: same origin for the app and (mocked) `/api`. */
export async function serveApp(): Promise<App> {
  const server: PreviewServer = await preview({
    root: WEB_ROOT, logLevel: 'warn', build: { outDir: DIST },
    // Port 0: the OS picks a free one, so two runs on one machine never collide.
    preview: { host: '127.0.0.1', port: 0, strictPort: false },
  });
  const url = server.resolvedUrls?.local[0];
  if (!url) throw new Error('a11y: preview server did not report a URL');
  return { url: url.replace(/\/$/, ''), close: () => server.close() };
}

export function launchBrowser(): Promise<Browser> {
  return chromium.launch();
}

export type Theme = 'light' | 'dark';

export interface ScanContextOptions {
  theme: Theme;
  /** Signed in as this user; `null` = signed out (the login screen). */
  user?: User | null;
  viewport?: { width: number; height: number };
}

export interface ScanContext {
  context: BrowserContext;
  mock: Mock;
}

/**
 * A browser context that behaves like a signed-in session of the real app.
 *
 * - `serviceWorkers: 'block'`: the PWA's worker would answer requests itself,
 *   and Playwright's `route` never sees what a worker answers.
 * - the token, user, language and theme are written where the app reads them
 *   (`AppRoot`, `ThemeContext`) before any page script runs.
 */
export async function newScanContext(browser: Browser, opts: ScanContextOptions): Promise<ScanContext> {
  const user = opts.user === undefined ? USER : opts.user;
  const context = await browser.newContext({
    serviceWorkers: 'block',
    viewport: opts.viewport ?? { width: 1280, height: 800 },
    locale: 'de-DE',
    reducedMotion: 'reduce',
  });
  await context.addInitScript(([signedIn, theme]) => {
    localStorage.setItem('language', 'de');
    localStorage.setItem('theme', theme);
    if (signedIn) {
      localStorage.setItem('token', 'a11y-token');
      localStorage.setItem('user', signedIn);
    }
  }, [user ? JSON.stringify(user) : '', opts.theme] as const);

  const mock = createMock(user ?? USER);
  await context.route('**/api/**', async (route) => {
    const request = route.request();
    const reply = mock.reply({ method: request.method(), url: new URL(request.url()) });
    const { status = 200, body, contentType } = reply;
    if (body === undefined) return route.fulfill({ status });
    return route.fulfill({
      status,
      contentType: contentType ?? (typeof body === 'string' ? 'text/plain' : 'application/json'),
      body: typeof body === 'string' ? body : JSON.stringify(body),
    });
  });
  return { context, mock };
}

export interface ScanResult {
  findings: Finding[];
  axeVersion: string;
}

/** One axe run over the page as it stands. Waits for the page to settle first. */
export async function scanPage(page: Page, target: string): Promise<ScanResult> {
  await page.waitForLoadState('networkidle');
  const result = await new AxeBuilder({ page }).withTags(WCAG_TAGS).analyze();
  const findings = findingsFromViolations(target, result.violations);
  return { findings, axeVersion: result.testEngine.version };
}
