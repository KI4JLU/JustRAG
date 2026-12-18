import { MotionGlobalConfig } from 'framer-motion';
import { afterEach } from 'vitest';
import { commands } from 'vitest/browser';
import type { AxeViolation } from '../src/a11y/report';
import type { StoryScan } from '../src/a11y/storyRatchet';

/* The accessibility ratchet for stories — the browser half. The comparison with the baseline is in
 * src/a11y/storyRatchet.ts (Node), registered as a Vitest browser command in vitest.config.ts.
 *
 * A Vitest setup file of the two `storybook` projects, so it exists only in the test runs and plain
 * Storybook never loads it. Storybook's a11y addon runs axe on every story and hands the result to
 * Vitest as `task.meta.reports`; this reads it after the story's test and fails the test when the
 * ratchet objects. The addon keeps `test: 'todo'` (the sidebar markers are unchanged) and nothing here
 * runs axe a second time.
 *
 * It is a Vitest hook and not a Storybook `afterEach` on purpose: Storybook runs its afterEach hooks in
 * reverse order, so a hook of the preview file runs before the addon has produced its result.
 */

/* Motion is frozen first. axe blends a text colour with the opacity of its ancestors, and Login,
 * AuthenticatedApp and SystemHealthDashboard fade their <main> in with framer-motion, so a run that
 * catches the fade measures a heading at ~2 % opacity (ratio 1.08, #1a1c1f on #121417) and the
 * findings move from one story to the next. `skipAnimations` is framer-motion's own switch for tests
 * (jump to the final frame); the style does the same for CSS colour transitions, which the
 * light-to-dark flip would otherwise catch half way. Neither changes a colour at rest, which is all
 * a contrast check is about. The spinner only rotates, so it keeps turning (ConnectionTesting asserts that). */
MotionGlobalConfig.skipAnimations = true;
const freeze = document.createElement('style');
freeze.textContent = [
  '*, *::before, *::after { transition: none !important; }',
  '*:not(.animate-spin), *:not(.animate-spin)::before, *:not(.animate-spin)::after { animation: none !important; }',
].join('\n');
document.head.appendChild(freeze);

declare module 'vitest/browser' {
  interface BrowserCommands {
    a11yStory: (scan: StoryScan) => Promise<string>;
  }
}

interface A11yReport {
  type: string;
  result?: { violations?: AxeViolation[]; testEngine?: { version: string } };
}

afterEach(async ({ task }) => {
  const storyId = task.meta.storyId as string | undefined;
  if (!storyId || task.result?.state === 'fail') return; // not a story test, or already red for its own reason

  // The colour scheme the story was painted in: the app writes it onto <html> (.storybook/preview.tsx).
  const theme = document.documentElement.dataset.theme;
  if (theme !== 'light' && theme !== 'dark') {
    throw new Error(`story:${storyId}: cannot tell the colour scheme (data-theme is "${theme}").`);
  }
  const target = `story:${storyId} [${theme}]`;

  // A story that switches the addon off would otherwise drop out of the audit unnoticed.
  const reports = (task.meta.reports ?? []) as A11yReport[];
  const result = reports.find((r) => r.type === 'a11y')?.result;
  if (!result?.violations || !result.testEngine) {
    throw new Error(`${target}: no axe result. A story may not switch the a11y addon off (parameters.a11y.test).`);
  }

  const message = await commands.a11yStory({
    target,
    violations: result.violations,
    axeVersion: result.testEngine.version,
  });
  if (message) throw new Error(message);
});
