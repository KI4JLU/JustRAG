import type { Preview } from '@storybook/react-vite';
import base from '../.storybook/preview';

/**
 * Project annotations for the dark run. One override on top of ../preview.tsx,
 * which is otherwise reused verbatim (decorator, API mock, toolbar, and the
 * a11y ratchet, which reads the theme from the DOM, so a dark finding is keyed
 * `story:<id> [dark]`):
 *
 * - `initialGlobals.theme = 'dark'` — the portable-story runtime merges
 *   `{ ...initialGlobals, ...story.globals }`, so every story rendered by this
 *   project mounts through `withAppShell` in dark mode without carrying a pin
 *   of its own. Same mechanism the toolbar uses, same `localStorage` seed.
 *
 * Every story runs here, with every WCAG rule — not only the colour rules, as
 * the earlier `a11y-dark` run did. The structural rules report the same DOM in
 * both schemes, so their baseline entries come in pairs; a rule that differs
 * between the two is exactly the theme-dependent finding.
 */
const preview: Preview = {
  ...base,
  initialGlobals: {
    ...base.initialGlobals,
    theme: 'dark',
  },
};

export default preview;
