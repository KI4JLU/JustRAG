# Release notes („Neuigkeiten")

One file per release, `vYY.M.N.md`, named after the release tag. The web app
bundles these files: they fill the public page `/changelog` and the body of
the release notification. A release without a file shows the generic text.

Written for users, in plain language: what they can do now that they could
not before. No commit lists, no PR numbers, no migrations, no ops or security
details — those stay in `CHANGELOG.md`.

## Format

```md
---
date: 2026-12-11
title.de: Öffentlichen Themen beitreten und Themen bewerten
title.en: Join public topics and rate them
---

<!-- de -->

Two to four sentences of Markdown, bullets where they help.

<!-- en -->

The same in English.
```

- `date` is the release day, `title.*` one line each (it is also the
  notification's body).
- Both languages are required; `entries.test.ts` fails on a file that does not
  parse.

## Writing one

In the release prep (`docs/runbooks/release.md`), after the version is known:

```bash
scripts/draft-release-notes.sh vYY.M.N
```

It collects the PRs merged into `development` since the last release and has
Claude draft this file. Edit the draft, then commit it with the release prep;
the release PR is its review.
