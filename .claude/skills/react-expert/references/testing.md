# Testing the web app

vitest (`unit` and `storybook` projects) + Testing Library + jsdom.

## Recipes that bit us

- **jsdom `localStorage` is broken on Node 25.** Inject an in-memory `Storage`
  in tests; never rely on `window.localStorage`.
- **Sonner toasts in jsdom**: use `fireEvent.click` on toast buttons
  (`setPointerCapture` is missing). A vitest `Errors` line fails CI even when
  every test passes.
- **Defaults changed → seed state.** When a store default flips (e.g.
  `live` / `formatted` on), tests that assumed the old default seed a session
  with explicit values in setup, and one dedicated test pins the new default.
- **Unreleased DS in tests** (DS changes not yet tagged): temporarily alias
  `@ki4jlu/design-system` to the DS worktree `src/index.ts` and symlink the DS
  worktree's `node_modules/react` + `react-dom` to the JustRAG ones (duplicate
  React otherwise). Revert after use; once the pin is released none of this is
  needed.
- `tsc --noEmit` is a no-op here; use `tsc -b`.
- Don't run `prettier --write` on touched files (it rewrites unrelated lines);
  keep the surrounding style.

## Long lists and chunked rendering

Anything chunked, virtualised or memoised for scale gets a test with a long
list (≈100 items): every item eventually present, edits land on the right row,
nothing lost on save. Use `findBy*` / `waitFor` for rows that arrive in later
turns.

## Performance checks

There is no automated lag test. Performance work is measured in the browser on
the dev preview with the large dataset (see `performance.md` § Measure first) and
the numbers go in the PR description.

## Gates before handoff

```bash
cd web && npm run lint && npm run build && npm run test && npm run test:stories
```

`npm run test` does **not** run the Storybook play tests; CI's `web` job runs
`test:stories` separately (Chromium). A DS pin bump that changes geometry breaks
them — the 0.56 bump once turned `development` red on a story `npm run test`
never ran. Type-check with `tsc -b`.

Docs touched by a view change: `docs/ui-views.md`; error codes:
`docs/user-error-messages.md`.
