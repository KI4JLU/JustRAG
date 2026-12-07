---
name: react-expert
description: React expertise for the JustRAG web app (web/, React 19 + Vite + vitest + the JLU design system) — performance (re-renders, memoisation, long lists, dialogs, bundle size, data fetching), design-system rules (layout only in the DS, no heavy controls per row), UI copy and quality floor, testing recipes. Use for any React/UI implementation or review, before writing a component, list, form or dialog, and before running the web gates. Performance rules are adapted from Vercel's react-best-practices (MIT), cut to what applies to a client-side Vite app.
---

# React expert

Four reference guides. Read the one that matches the task before writing or
reviewing UI code; read all four for a full review.

| Area | Read | Covers |
|---|---|---|
| Performance | `references/performance.md` | the lag budget, measuring in the browser, re-renders and memoisation, long lists and dialogs, heavy controls, rendering, bundle size, client data fetching, JS hot paths |
| Design system | `references/design-system.md` | layouts only in the DS, no `data-slot` selectors, fixing defects in the DS, the DS dev loop and release flow, hand-built vs registry components, dialogs, navigation |
| Copy and quality | `references/copy-and-quality.md` | UI copy rules (de/en), error messages, the accessibility / responsive floor, restraint; when creative visual design applies at all |
| Testing | `references/testing.md` | vitest + jsdom recipes (storage, Sonner, DS alias), long-list tests, play tests, the web gates |

## Precedence

`CLAUDE.md` and the `jlurag` skill win over these guides where they differ.
The design system decides how the app looks: this skill never invents palettes,
fonts or layouts for a view. Creative visual design belongs to building a new
component in the DS itself, and even there the DS tokens come first.

## Always

1. **Frontend performance is a requirement** (`CLAUDE.md` § Frontend). A keystroke
   well under ~50 ms, a dialog open under ~0.5 s, with realistic large data
   (hundreds of rows). Pass through `references/performance.md` § Checklist for
   every list, form or dialog that can grow.
2. React is 19.2 and **no React Compiler is on**: memoisation is manual and
   deliberate. `useEffectEvent` and `<Activity>` are available.
3. Measure before and after a performance fix, in the browser, with the large
   dataset. Report the numbers.
4. A control that is slow at scale is fixed in the design system, not worked
   around per view.
5. Gates: `references/testing.md` § Gates.
