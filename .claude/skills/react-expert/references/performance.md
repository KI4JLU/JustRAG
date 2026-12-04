# React performance

Adapted from Vercel's `react-best-practices` (vercel-labs/agent-skills, MIT),
ordered by impact. Dropped: everything for Next.js / React Server Components
(`server-*`, `next/dynamic`, hydration, `after()`, `React.cache`). JustRAG's web
app is a client-side Vite SPA. Add our own rules where we learned them the hard
way (marked **JLU**).

## Lag budget

- Keystroke in a field: well under ~50 ms.
- Opening a dialog or view: under ~0.5 s to a usable first paint.
- Scrolling and typing stay smooth with **realistic large data**: hundreds of
  rows (an imported glossary has ~400 pairs), long chats, large tables.
- Test with that data, not with three demo rows.

## Measure first (JLU)

Guessing wastes time. The glossary dialog looked like "re-render" and was in fact
two problems: 818 Base UI `Select`s cost ~1.8 s of mount, and every keystroke
re-rendered all rows (~800 ms).

1. Reproduce with a large dataset in the dev preview.
2. Time it in the browser (`preview_evaluate` with `performance.now()` around
   the interaction and one `requestAnimationFrame` after it; or the React
   Profiler). Look at mount, first keystroke, steady keystroke separately.
3. Count what is mounted (`document.querySelectorAll('[role=combobox]').length`)
   before assuming render cost.
4. Fix the biggest cost, measure again, report both numbers.

Note the first one or two interactions after mount are often slow (layout,
lazy work) and are measured apart from steady state.

## Checklist for lists, forms and dialogs that can grow (JLU)

- [ ] Row is its own `memo` component; props are primitives or stable references.
- [ ] Callbacks passed to rows are stable (`useCallback` with functional
      `setState`, row id as an argument — not an inline closure per row).
- [ ] One edit re-renders one row (verify with the Profiler or a render counter).
- [ ] Long list: first screenful at once, the rest in chunks over later turns
      (`setTimeout 0`) or virtualised; `content-visibility: auto` with
      `contain-intrinsic-size` on rows.
- [ ] **No heavy control per row** of an unbounded list (Base UI `Select`,
      popover, combobox, editor). Use a native element or a lighter DS
      component; a slow DS control gets fixed in the DS.
- [ ] Derived data is computed in render or `useMemo`, not synced via effects.
- [ ] A test with a long list exists for anything chunked or virtualised
      (all items present, nothing lost on save).
- [ ] Measured in the browser with the large dataset; numbers reported.

## 1. Re-renders (highest value here)

- **Derive state during render**, not in an effect. State that mirrors other
  state or props plus an effect to sync it is a bug source and a double render.
- **Defer reads**: don't subscribe to state (URL params, store) that is only
  read inside a callback. Read it in the handler.
- **Extract memoised components**: `memo` the row or the expensive subtree so
  unrelated state changes skip it. Without the Compiler this is manual.
- **Hoist default non-primitive props** (`[]`, `{}`, `() => {}`) out of memoised
  components to module constants, or `memo` is defeated every render.
- **No components defined inside components.** They remount every render:
  lost input focus, restarted animations, state reset.
- **Narrow effect dependencies**: depend on `user.id`, not `user`; on a derived
  boolean (`isMobile`), not a continuous value (width).
- **Subscribe to derived booleans**: a media-query hook that flips at the
  threshold beats tracking window width on every pixel.
- **Functional `setState`** (`setRows(prev => …)`) gives stable callbacks with
  empty dependencies and no stale closures.
- **Lazy initial state**: `useState(() => expensive())` when the initialiser is
  not a literal or primitive.
- **Don't `useMemo` a trivial primitive expression** (`a || b`); the bookkeeping
  costs more.
- **Split hooks with independent dependencies**: filter and sort in separate
  memos, unrelated effects in separate effects.
- **Interaction logic in event handlers**, not in "set flag, then effect reacts".
- **Transitions**: `startTransition` for non-urgent updates (scroll-driven,
  filter changes); `useDeferredValue` on the query when filtering a big list on
  each keystroke, memoising the filter on the deferred value. Use
  `useTransition`'s `isPending` instead of a manual `isLoading` around `await`.
- **Refs for transient, high-frequency values** (mouse position, scroll offset)
  instead of state.
- `useEffectEvent` for callbacks an effect must call but must not re-run on;
  never put its result in a dependency array. Initialise app-wide setup once
  (module scope or entry), not in `useEffect([])` of a component that remounts.

## 2. Rendering

- **`content-visibility: auto`** (+ `contain-intrinsic-size`) for long lists:
  the browser skips layout and paint of off-screen rows.
- Hoist static JSX (skeletons, icons) out of the component.
- **Conditional render with a ternary** (`count > 0 ? <Badge/> : null`), never
  `count && <Badge/>` (renders `0`).
- `<Activity mode>` to hide/show an expensive subtree and keep its state,
  instead of unmounting it.
- Animate a wrapper `div`, not the `<svg>` element; round SVG path precision
  (`svgo --precision=1`).

## 3. Bundle size

- No barrel imports for big icon/UI libraries; import from the module path (or
  confirm the bundler tree-shakes the package).
- Lazy-load (`React.lazy` / dynamic `import()`) heavy, rarely used pieces: the
  Markdown editor, charts, code viewers, admin panels, dialogs behind a click.
- Load third-party / analytics code after first paint.
- Use statically analysable import paths (an explicit map of `() => import()`),
  not paths built from variables.
- Preload on intent: start the dynamic import on hover/focus so it is ready by
  the click.
- Check the effect with `vite build` output sizes before and after.

## 4. Client data fetching

- One request per key, shared by all consumers. The app has no query library
  (`web/src/api.ts` + hooks in `web/src/hooks/`, TanStack Router only): reuse the
  existing hook or cache for a resource instead of adding a `useEffect` + local
  state fetch that fires once per component instance. Don't add SWR / TanStack
  Query for one view.
- Start independent requests together (`Promise.all`); never chain unrelated
  awaits. Await late, in the branch that needs the result; check cheap
  synchronous conditions before awaiting a flag or remote value.
- Suspense / skeletons around the part that waits so the shell paints first
  (skeleton at final size — see the design-system guide).
- One shared `window` listener for global events instead of one per hook
  instance; `{ passive: true }` for scroll/touch/wheel listeners that never
  `preventDefault()`.
- localStorage: versioned key, store only what the UI needs, try/catch every
  read and write, and cache reads in memory.

## 5. JavaScript hot paths

Only matters on large data or in per-keystroke / per-frame code.

- `Map` / `Set` for repeated lookups; no `array.find` / `includes` inside a loop.
- One loop instead of several `filter`/`map` passes; `flatMap` instead of
  `map().filter(Boolean)`; early return on first hit.
- Min/max with a loop, not a sort; don't spread huge arrays into `Math.max`.
- Hoist `RegExp` creation out of render and loops (a `/g` regex keeps
  `lastIndex` between calls).
- Cache pure function results in a module-level `Map` when called repeatedly
  with the same input.
- Batch DOM writes, then read once (no read–write–read layout thrash); toggle a
  class instead of many style writes.
- `toSorted()` instead of `sort()` on props and state (never mutate them).
- `requestIdleCallback` for non-critical work (persistence, analytics,
  prefetch) with a `setTimeout` fallback; not for work the user waits on.

## Known measured numbers (JLU)

- Glossary edit dialog, 409 pairs: mount 2.8 s → ~0.45 s, steady keystroke
  ~800 ms → ~20 ms (memoised rows, chunked render, native language `<select>`
  instead of 2 Base UI `Select` per row).
