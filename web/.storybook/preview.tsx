import type { Decorator, Preview } from '@storybook/react-vite';
import { ThemeProvider } from '../src/contexts/ThemeContext';
import { ToastProvider } from '../src/contexts/ToastContext';
import { RouterHarness } from '../src/test/router';
import { WCAG_TAGS } from '../src/a11y/report';
import { installApiMock, type ApiMockParameters } from './mockApi';
import './preview.css';

/**
 * The two schemes the toolbar offers. NOT the app's full theme model, which is
 * `light | dark | system` since KI-779 — and deliberately so: `system` resolves
 * against whatever colour scheme the machine running the stories prefers, so a
 * story pinned to it would assert a different thing on a developer's laptop
 * than in CI. The toolbar's job is to render each painted scheme
 * deterministically; `system` is a preference, not a scheme, and it is covered
 * by src/hooks/useThemeAndLanguage.test.ts instead.
 */
type ThemeName = 'light' | 'dark';

/**
 * Bridges the Storybook toolbar selection into the app's REAL theme
 * mechanism, so a story exercises the same runtime the browser does.
 *
 * The mechanism below is UNCHANGED by KI-779, and the reasoning it rests on
 * still holds verbatim — only the component reading the storage key moved. The
 * app's `ThemeProvider` now mounts the design system's `ThemeProvider` in
 * uncontrolled mode, and THAT is what reads `localStorage['theme']` in a
 * `useState` initialiser and writes `data-theme` onto <html> from its own
 * effect. It does expose a real `setTheme` now (the DS toggle needs one), but
 * the toolbar still cannot push a value in from OUT here: nothing above the
 * provider can call a hook that lives below it. So the seed-then-initialise
 * route is still the only one, and the write still has to be here in the
 * decorator body rather than in an effect — it must land BEFORE the provider's
 * state initialiser runs, and a child's initialiser runs after the parent's
 * render body. The write is idempotent.
 *
 * `key={theme}` is likewise still load-bearing, and for the same reason: the
 * initialiser only runs on mount, so switching the global has to remount the
 * provider. Seeding `'light'`/`'dark'` is also what keeps the stories
 * deterministic under the tri-state model — both are PINNED choices the DS
 * provider honours verbatim, so no story's appearance depends on the host's OS
 * preference. The story itself never touches `data-theme` — the app still sets
 * it, which is the point of testing the real mechanism rather than a picture
 * of it.
 */
const withAppShell: Decorator = (Story, context) => {
  const theme: ThemeName = context.globals.theme === 'dark' ? 'dark' : 'light';
  localStorage.setItem('theme', theme);

  return (
    <ThemeProvider key={theme}>
      {/* LegalPage calls useToast() for its load-failure path; Login renders
        * LegalPage, so the provider belongs around every story rather than
        * around one of them.
        *
        * KNOWN FIDELITY GAP, and the reason it is kept global rather than
        * narrowed (card KI-740): a provider mounted for EVERY story cannot
        * tell you whether the app mounts it on every ROUTE. It did not —
        * `ToastProvider` sat in AuthenticatedApp, so the legal pages threw
        * `useToast must be used within ToastProvider` before login while all
        * six `Pages/LegalPage` stories rendered perfectly. Storybook showed a
        * working page; the developer found the crash in the real app.
        *
        * KI-740 moved the provider and its container to App.tsx's root, so
        * this decorator now MIRRORS production instead of over-supplying it —
        * which is why it was not narrowed: a per-story provider would be less
        * faithful than the app, not more. What does not change is the
        * structural limit: a story renders a component under whatever this
        * file supplies, so no story can ever catch a provider that production
        * mounts on only some routes. That guard is a route-level test —
        * `src/app/App.unauthenticated.test.tsx`, which renders the real App and
        * the real provider tree — and any new globally provided context here
        * needs the same kind of test rather than the assurance of a green
        * story. The container is deliberately NOT added: it would make
        * toasts appear in unrelated stories' screenshots.
        */}
      <ToastProvider>
        {/* The app mounts its router at the root, around every route
          * (App.tsx), so this mirrors production like the providers above.
          * A story that cares where it is sets `parameters.route` (default
          * "/"); Login reads it for the legal pages and the /admin
          * breakglass. */}
        <RouterHarness path={typeof context.parameters.route === 'string' ? context.parameters.route : '/'}>
          <Story />
        </RouterHarness>
      </ToastProvider>
    </ThemeProvider>
  );
};

const preview: Preview = {
  globalTypes: {
    theme: {
      description: 'Colour scheme (data-theme on <html>)',
      toolbar: {
        title: 'Theme',
        icon: 'mirror',
        items: [
          { value: 'light', title: 'Light' },
          { value: 'dark', title: 'Dark' },
        ],
        dynamicTitle: true,
      },
    },
  },
  initialGlobals: {
    theme: 'light',
  },
  decorators: [withAppShell],
  // Runs before every story render, in Storybook and in the Vitest browser
  // run alike. The returned callback is the teardown, so the axios adapter is
  // restored when the story is switched and one story's mock can never leak
  // into the next.
  beforeEach: (context) =>
    installApiMock((context.parameters.api ?? {}) as ApiMockParameters),
  parameters: {
    controls: {
      matchers: {
        color: /(background|color)$/i,
        date: /Date$/i,
      },
    },
    // 'todo' (the design system's setting too): axe findings surface as amber
    // markers in the Storybook sidebar and the addon itself does not fail the
    // run. The failing is a11yRatchet.setup.ts's job (a Vitest setup file of
    // the two test projects): a violation that is not in src/a11y/baseline.json
    // fails its story, so the existing backlog does not block anything and
    // cannot grow.
    // The WCAG 2.1 A/AA tags are the same set the page scan uses, so a rule
    // means the same thing in both and best-practice rules stay out.
    a11y: {
      test: 'todo',
      options: { runOnly: { type: 'tag', values: WCAG_TAGS } },
    },
  },
  tags: ['autodocs'],
};

export default preview;
