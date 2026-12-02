# Design system rules

`web/` is React 19 + Vite + vitest; UI comes from `@ki4jlu/design-system`
(a `github:KI4JLU/Design-System#vX.Y.Z` tag pin). The DS decides the look.

## Where a fix belongs

- **Style or geometry defects are fixed in the DS repo and released**, never
  worked around in `web/`. Same for a control that is slow at scale.
- **Layout lives only in the DS.** Views compose DS layouts (`AppShellLayout`,
  `ChatStage` / `ChatStageColumn`, `GridLayout`, `DashboardLayout`,
  `AuthLayout`, `TableLayout`, `SectionedGridLayout`). No geometry in app CSS,
  no `[data-slot]` selectors, no `--chat-*` / `--app-shell-*` maths, no
  hand-written `data-slot="chat-stage…"` fakes. `web/src/test/layoutGuard.test.ts`
  fails on new geometry; remove baseline lines when geometry goes (the baseline
  only shrinks). A missing layout is built in the DS first.
- **Hand-built components follow the registry API.** Search the shadcn
  registries and existing app components first. Registry components go in via
  `shadcn add`, only normalised, never hand-ported. Own DS components follow the
  shadcn contract: compound parts, `value` / `onValueCommit`, `asChild`,
  `data-slot`.
- Don't hand-roll what the DS has (`Markdown`, `MarkdownField`, `SwitchRow`,
  `Highlight`, `fieldVariants`, `cn`, …). If a native element is used for scale
  (e.g. a `<select>` per row), style it with the DS variants (`fieldVariants`).

## Dev loop and release

- Against the local DS checkout: `cd web && npm run dev:ds` or
  `DS_LOCAL=<path> npm run dev` (dev server only). `tsc -b`, `vite build` and
  vitest use the pinned package, so bump the pin before merging DS-dependent work.
- Consumer-driven DS changes: edit in the DS worktree, preview through
  `DS_LOCAL`, let Sten look, and only when told to commit run the DS gates,
  Codex review, PR, merge and release.
- DS release → consumer: PR → CI green → base contains `origin/main` →
  `gh pr merge --squash --admin --delete-branch` → annotated tag `vX.Y.Z` on the
  squash sha → publish run. Then in JustRAG set the `github:` pin in
  `web/package.json`, drop the lock entries for `node_modules/@ki4jlu/design-system*`,
  `rm -rf` the installed copy, `npm install`, and verify the installed
  `resolved` ends in the merge sha (npm silently keeps the old commit otherwise).
  Regenerate lockfiles with the current npm 11.x (`npx npm@11`), not the local one.

## UI conventions

- **Dialog actions go in `DialogFooter`**, never the header, even if a mockup
  shows otherwise.
- **Back navigation** in new views: a "‹ Parent · Level" breadcrumb above the
  title, not a ← icon; Abbrechen / Fertig return to the parent view.
- **NavItem `level="sub"`** is for static sub-pages only, never dynamic or
  API-fetched list items.
- **Loading**: default is a skeleton at final size. No empty reserved slots, no
  entrance fade-ins.
- Settings windows: a new setting's label key goes into the search keyword
  files (`adminSearchKeywords.ts`, `userSettingsSearchKeywords.ts`,
  `kbSettingsSearchKeywords.ts`); the settings search test fails otherwise.
- Every view is a URL; dialogs live in URL parameters (`?admin=`, `?settings=`,
  `?topic=`) via `web/src/routing/urlDialog.ts`. Document views in
  `docs/ui-views.md`.
- Mobile breakpoint: `useIsMobile` (max-width 767px). Don't change it without
  running `App.authenticated-topic-search.test.tsx` — aligning it to the shell
  breakpoint broke that test once.
