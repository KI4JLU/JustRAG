/* Keyboard smoke tests: what axe cannot see.
 *
 * axe checks that a control CAN be reached; it does not press Tab. These tests
 * drive the built app with the real keyboard — Tab, Shift+Tab, Enter, Escape —
 * and assert the behaviours WCAG 2.1.1 (keyboard), 2.1.2 (no keyboard trap),
 * 2.4.1 (bypass blocks) and 2.4.3 (focus order) are about:
 *
 *   - the skip link is the first stop and lands in the content,
 *   - every stop has an accessible name,
 *   - a dialog holds focus in both directions and gives it back on Escape.
 *
 * Selectors are roles and labels, so a markup refactor does not break them;
 * only a change in behaviour does. Assertions use `expect.poll` where focus
 * moves after a state update, instead of fixed waits.
 */
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import type { Browser, Locator, Page } from 'playwright';
import { launchBrowser, newScanContext, serveApp, type App } from './harness';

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

/** A signed-in page, loaded and idle, with the focus at the top of the document. */
async function open(path: string, ready: string): Promise<{ page: Page; close(): Promise<void> }> {
  const { context } = await newScanContext(browser, { theme: 'light' });
  const page = await context.newPage();
  await page.goto(`${app.url}${path}`);
  await page.locator(ready).first().waitFor({ state: 'visible' });
  await page.waitForLoadState('networkidle');
  return { page, close: () => context.close() };
}

interface Stop {
  /** `<tag> "name"` — for failure messages. */
  label: string;
  /** The accessible name as far as the DOM states it; empty when there is none. */
  name: string;
  inMain: boolean;
  inDialog: boolean;
  visible: boolean;
}

/** Describes the element that has focus. */
function focused(page: Page): Promise<Stop> {
  return page.evaluate(() => {
    const el = document.activeElement as HTMLElement | null;
    if (!el || el === document.body) return { label: '<body>', name: '', inMain: false, inDialog: false, visible: false };
    const byId = (el.getAttribute('aria-labelledby') ?? '').split(/\s+/)
      .map((id) => document.getElementById(id)?.textContent ?? '').join(' ').trim();
    const labels = (el as HTMLInputElement).labels ? Array.from((el as HTMLInputElement).labels ?? []) : [];
    const name = (el.getAttribute('aria-label') || byId || labels.map((l) => l.textContent).join(' ')
      || el.textContent || el.getAttribute('title') || el.getAttribute('alt') || '').replace(/\s+/g, ' ').trim();
    const box = el.getBoundingClientRect();
    return {
      label: `<${el.tagName.toLowerCase()}> "${name.slice(0, 40)}"`,
      name,
      inMain: !!el.closest('main'),
      inDialog: !!el.closest('[role="dialog"], [role="alertdialog"]'),
      visible: box.width > 0 && box.height > 0,
    };
  });
}

/**
 * Presses Tab (or Shift+Tab) `count` times and returns every stop. Past the last
 * control focus leaves the document for the browser's own UI, which a page sees
 * as `<body>`; that wrap-around is not a stop of the page and is left out.
 */
async function walk(page: Page, count: number, key: 'Tab' | 'Shift+Tab' = 'Tab'): Promise<Stop[]> {
  const stops: Stop[] = [];
  for (let i = 0; i < count; i++) {
    await page.keyboard.press(key);
    const stop = await focused(page);
    if (stop.label !== '<body>') stops.push(stop);
  }
  return stops;
}

/** The first stop of the page itself: the document wrap-around is not counted (see `walk`). */
async function firstStop(page: Page): Promise<Stop> {
  for (let i = 0; i < 3; i++) {
    await page.keyboard.press('Tab');
    const stop = await focused(page);
    if (stop.label !== '<body>') return stop;
  }
  throw new Error('Tab never reached a control of the page');
}

describe('skip link', () => {
  it.each([
    ['/', 'h1', /Zum Inhalt springen/],
    ['/files', 'h1', /Zum Inhalt springen/],
  ])('on %s is the first Tab stop and lands in the content', async (path, ready, name) => {
    const { page, close } = await open(path, ready);
    try {
      expect((await firstStop(page)).name).toMatch(name);
      await page.keyboard.press('Enter');
      // The link jumps to the content landmark; the next Tab stop is then inside it.
      await page.keyboard.press('Tab');
      await expect.poll(async () => (await focused(page)).inMain, { message: 'focus after the skip link' }).toBe(true);
    } finally {
      await close();
    }
  });

  it('in a chat jumps to the message field', async () => {
    const { page, close } = await open('/c/mx0sPk9QSmGLcgw9Tl9qAQ', 'main');
    try {
      // The message field has focus on load, so the first Tab leaves the page and the skip link follows.
      expect((await firstStop(page)).name).toMatch(/Zum Chat springen/);
      await page.keyboard.press('Enter');
      await expect.poll(async () => (await focused(page)).label, { message: 'focus after the skip link' }).toMatch(/^<(textarea|input|div)>/);
      expect((await focused(page)).inMain).toBe(true);
    } finally {
      await close();
    }
  });
});

describe('tab order', () => {
  /* KNOWN DEFECT, pinned: the sidebar's resize handle is focusable and named,
   * but it is 0 px wide, so its focus indicator cannot be seen (WCAG 2.4.7).
   * The test compares to this exact list: a new invisible stop fails it, and so
   * does fixing the handle until it is removed from here. */
  const KNOWN_INVISIBLE_STOPS = ['<div> "Linke Seitenleiste Größe ändern"'];

  it('gives every stop on the overview a name, shows it, and reaches the content', async () => {
    const { page, close } = await open('/', 'h1');
    try {
      const stops = await walk(page, 40);
      const unnamed = stops.filter((s) => s.name === '').map((s) => s.label);
      const hidden = stops.filter((s) => !s.visible).map((s) => s.label);
      expect(unnamed, 'stops without an accessible name').toEqual([]);
      expect([...new Set(hidden)], 'stops that are not visible').toEqual(KNOWN_INVISIBLE_STOPS);
      expect(stops.some((s) => s.inMain), 'Tab reaches the main content').toBe(true);
    } finally {
      await close();
    }
  });

  it('is not a keyboard trap: Shift+Tab walks back out of the content', async () => {
    const { page, close } = await open('/', 'h1');
    try {
      const forward = await walk(page, 40);
      const firstInMain = forward.findIndex((s) => s.inMain);
      expect(firstInMain).toBeGreaterThan(-1);
      // From the first stop inside the content, Shift+Tab must leave it again.
      const back = await walk(page, 40, 'Shift+Tab');
      expect(back.some((s) => !s.inMain)).toBe(true);
    } finally {
      await close();
    }
  });
});

/** Opens a dialog and waits until focus is inside it. */
async function openDialog(page: Page, opener: () => Promise<void>): Promise<Locator> {
  await opener();
  const dialog = page.getByRole('dialog');
  await dialog.waitFor({ state: 'visible' });
  await expect.poll(async () => (await focused(page)).inDialog, { message: 'focus moves into the dialog' }).toBe(true);
  return dialog;
}

/** Focus stays inside the open dialog in both directions, and every stop in it has a name. */
async function expectFocusTrapped(page: Page) {
  const forward = await walk(page, 30);
  expect(forward.filter((s) => !s.inDialog).map((s) => s.label), 'Tab leaves the dialog').toEqual([]);
  const backward = await walk(page, 30, 'Shift+Tab');
  expect(backward.filter((s) => !s.inDialog).map((s) => s.label), 'Shift+Tab leaves the dialog').toEqual([]);
  expect(forward.filter((s) => s.name === '').map((s) => s.label), 'dialog stops without a name').toEqual([]);
}

/** Escape closes the dialog and focus is somewhere the user can continue from, not lost on the page. */
async function expectEscapeReturnsFocus(page: Page, dialog: Locator) {
  await page.keyboard.press('Escape');
  await dialog.waitFor({ state: 'hidden' });
  await expect.poll(async () => (await focused(page)).label, { message: 'focus after Escape' }).not.toBe('<body>');
}

const openSettings = (page: Page) => async () => {
  await page.getByRole('button', { name: /grace/ }).click();
  await page.getByRole('menuitem', { name: 'Einstellungen' }).click();
};
const openNewTopic = (page: Page) => () => page.getByRole('button', { name: 'Neues Thema' }).first().click();

describe('dialogs', () => {
  it.each([
    ['settings', openSettings],
    ['new topic', openNewTopic],
  ])('the %s dialog holds focus in both directions', async (_name, opener) => {
    const { page, close } = await open('/', 'h1');
    try {
      await openDialog(page, opener(page));
      await expectFocusTrapped(page);
    } finally {
      await close();
    }
  });

  /* KNOWN DEFECTS — `it.fails` passes while the assertion fails and FAILS once
   * it holds, so fixing the dialog forces this line to be turned into an
   * ordinary `it` (the same ratchet as the axe baseline). Today focus falls to
   * `<body>` when either dialog closes, and a keyboard user starts again from
   * the top of the page (WCAG 2.4.3). */
  it.fails.each([
    ['settings', openSettings],
    ['new topic', openNewTopic],
  ])('the %s dialog returns focus when Escape closes it', async (_name, opener) => {
    const { page, close } = await open('/', 'h1');
    try {
      const dialog = await openDialog(page, opener(page));
      await expectEscapeReturnsFocus(page, dialog);
    } finally {
      await close();
    }
  });
});
