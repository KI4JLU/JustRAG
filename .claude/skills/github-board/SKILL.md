---
name: github-board
description: Manage the project board on GitHub — issues in the private repo KI4JLU/Atlas on org project 1 of KI4JLU. Use when the user wants to view, create, pick up, move, label, assign, comment on or close a task/issue/card, opens or edits a PR (to set its work-package milestone), groups PRs of a package, or asks what is on the board, in progress or in review.
---

# Project board (GitHub Issues + Projects)

All work is tracked as **issues in `KI4JLU/Atlas`** (private, planning only — no code) on the
org project **1** (`gh project … 1 --owner KI4JLU`, https://github.com/orgs/KI4JLU/projects/1).
Code PRs live in the code repos of `KI4JLU`.

**Everything starts in Atlas — point every team member there.** Issues are turned off on
`KI4JLU/JustRAG`; file bugs, features and tasks at
https://github.com/KI4JLU/Atlas/issues/new/choose (bug and feature templates set the issue type)
and follow the work on the board https://github.com/orgs/KI4JLU/projects/1. When a user reports
a bug or asks for a feature, send them there or create the Atlas issue for them; never suggest
opening an issue in a code repo.

Use `gh`, logged in as a member of the `KI4JLU` org (the token needs the `project` scope, and
`read:project` for `gh project` commands: `gh auth refresh -s project -s read:project`).
Issue tools of your editor or agent harness can create and read issues too, but they don't set
project fields — do that with `gh`.

## Mandatory: every PR names its planning issue

The board must show every change in the code repos, so **every PR into `development` or `main`
carries one of these lines in its description** (the PR template has the section):

```
Closes KI4JLU/Atlas#123        last PR of the issue — closes it when the PR lands in development
Refs KI4JLU/Atlas#123          partial work — moves the board status only
No planning issue: <reason>    nothing to plan (CI, typo, dependency); the PR gets its own card
```

- Every PR also needs an **assignee** (`gh pr create --assignee @me`); the required check **PR assignee** fails without one.
- The required check **Atlas issue link** fails without one (drafts pass with a notice until they
  are ready for review; the release PR `development → main` and bots are exempt). A named issue
  must exist in Atlas.
- No issue yet for real work? **Create it first** (below), then open the PR. Never invent a number.
- `development` and `main` take pull requests only — no direct pushes, no commit straight onto
  either branch.
- `.github/workflows/atlas-board-sync.yml` does the rest: it sets the issue's status from its open
  PRs (draft or stacked → In progress, ready for `development` → In review), closes issues named
  with `Closes` once the PR lands in `development` (also from a stacked PR), and puts a PR with
  `No planning issue:` on the board as a card of its own (In progress → In review → Done).
  Details in the header of `.github/scripts/atlas-board-sync.cjs`.

## IDs

- Project node id: `PVT_kwDOCre4H84BtEZl`
- **Status** field `PVTSSF_lADOCre4H84BtEZlzhrPkrg` — options:
  Backlog `adf6d525` · Todo `f75ad846` · In progress `47fc9ee4` · In review `cda4c8fb` · Done `98236657`
- **Native issue status** (org planning status, shown as the pill on board cards and in the issue
  panel) is separate from the project Status field — **set both** on every move. IDs:
  Backlog `IS_kgAC` · Todo `IS_kgAD` · In progress `IS_kgAE` · In review `IS_kgAI` · Done `IS_kgAF`
  · Not planned `IS_kgAG` · Duplicate `IS_kgAH`.
  `gh api graphql -f query='mutation($i:ID!,$s:ID!){setIssueStatus(input:{issueId:$i,statusId:$s}){clientMutationId}}' -f i=<issue node_id> -f s=IS_kgAI`
- **Priority** field exists but has no options yet — don't set it.
- Issue types (org-wide): `Task`, `Bug`, `Feature`, `Epic`.
- Labels in Atlas: `Refactor`, `idea`, `decision needed`, `blocked`, `deferred`, `documentation`, `question`.

## Project automation (already on)

- Item added → default Status; **Item closed / PR merged → Done**; sub-issues are auto-added.
- **New issues are NOT auto-added.** Add every new issue to the project right after creating it.

## Common operations

```bash
# Overview: what is open, by status
gh project item-list 1 --owner KI4JLU --limit 300 --format json \
  --jq '.items[] | select(.status != "Done") | "\(.status)\t#\(.content.number)\t\(.title)"' | sort

# Read an issue
gh issue view 123 -R KI4JLU/Atlas --comments

# Create, then add to the project (set the type if needed)
URL=$(gh issue create -R KI4JLU/Atlas --title "…" --body-file body.md --label Refactor)
gh project item-add 1 --owner KI4JLU --url "$URL"
gh api -X PATCH repos/KI4JLU/Atlas/issues/123 -f type=Bug

# Move to a status (item id first, then edit)
ITEM=$(gh project item-list 1 --owner KI4JLU --limit 300 --format json \
  --jq '.items[] | select(.content.number==123 and .content.repository=="KI4JLU/Atlas") | .id')
gh project item-edit --project-id PVT_kwDOCre4H84BtEZl --id "$ITEM" \
  --field-id PVTSSF_lADOCre4H84BtEZlzhrPkrg --single-select-option-id 47fc9ee4   # In progress

# Comment, assign, label, close
gh issue comment 123 -R KI4JLU/Atlas --body "…"
gh issue edit 123 -R KI4JLU/Atlas --add-assignee @me --add-label blocked
gh issue close 123 -R KI4JLU/Atlas --reason completed   # or: --reason "not planned"

# Sub-issue (parent 100, child 123 — needs the child's database id)
gh api repos/KI4JLU/Atlas/issues/100/sub_issues -F sub_issue_id=$(gh api repos/KI4JLU/Atlas/issues/123 --jq .id)
```

## Milestones: one per work package

Every PR belongs to a **work-package milestone**: all PRs for one issue — or for one package of
work (an `Epic` / parent issue and its sub-issues) — carry the **same milestone title** in every
code repo they land in. Milestones are per repo on GitHub, so the shared title is the link that
holds the package together across repos.

- **Name:** a short noun phrase for the package, 1–4 words, Title Case, no issue number
  (`Notifications`, `File/Artifacts Library`). Use the exact same string in every repo.
- **Description:** `Atlas#<n> — <one line on the scope>`, where `<n>` is the issue, or the parent
  issue for a package.
- **Which milestone:** a sub-issue uses its parent's milestone. Before inventing a name, look for
  an existing one (search below). If an issue could join an existing package or start its own and
  it's not obvious, ask.
- **Atlas: the work epic goes into the release milestone.** The package's Atlas issue (the
  `Epic` / parent issue) carries the milestone of the **next unreleased** version, named after
  `scripts/next-version.sh` without the `v` (`Release 26.12.1`; description `Done work since
  v<last tag> (<date>)`). Check the tags first — never put an epic into an already-tagged
  release; create the next one if missing. The release is the parent of its epics. Never
  create a work-package milestone in Atlas; package milestones live only in the code repos.
- **Progress across repos:** add every PR of the package to project 1 (`gh project item-add`) and
  set its Status (draft → In progress, ready → In review, merged → Done; adding an already-merged
  PR does not trigger the Done automation). The board then shows the package with the project
  filter `milestone:"<NAME>"`, which matches the title in every repo.
- **When:** set the milestone when you open the PR (`--milestone`), including drafts and every
  layer of a stacked PR. If you touch an open PR of the package that lacks it, add it.
- **Closing:** when the package's last PR is merged and the user says it's done, close the
  milestone in each repo that has it.

```bash
NAME="Notifications"; REPO=KI4JLU/<code-repo>

# Does the package exist anywhere? (all PRs of a package across the org)
gh search prs --owner KI4JLU --milestone "$NAME" --json repository,number,title,state \
  --jq '.[] | "\(.repository.nameWithOwner)#\(.number)\t\(.state)\t\(.title)"'
for r in $(gh repo list KI4JLU --no-archived --json name --jq '.[].name'); do
  gh api "repos/KI4JLU/$r/milestones?state=all&per_page=100" --jq ".[] | \"$r\t\(.state)\t\(.title)\t\(.description)\""
done

# Create it in this repo if missing (same title, same description)
gh api "repos/$REPO/milestones?state=all&per_page=100" --jq ".[] | select(.title==\"$NAME\") | .number"
gh api "repos/$REPO/milestones" -f title="$NAME" -f description="Atlas#214 — <scope>"

# Attach PRs (milestone must be open)
gh pr create -R "$REPO" --milestone "$NAME" …
gh pr edit 172 -R "$REPO" --milestone "$NAME"

# Close when the package is done (per repo)
gh api -X PATCH "repos/$REPO/milestones/<number>" -f state=closed
```

## Rules

- **Picking up work:** move the issue to **In progress** before you create a branch or edit
  code. Opening the PR → **In review**. Merge/close moves it to Done automatically.
- **Cite issues as `Atlas#123`** in conversation; in PR bodies and commits of other repos use the
  full `KI4JLU/Atlas#123` (cross-repo link). Never guess a number: read it from the
  `gh issue create` output.
- **PR bodies:** `Closes KI4JLU/Atlas#123` on the last PR of an issue, `Refs KI4JLU/Atlas#123` on
  the others, one line per issue, full `KI4JLU/Atlas#` form (a cross-repo link). The sync workflow
  closes the issue when the `Closes` PR reaches `development`; stacked PRs that merge into a
  feature branch close it when the stack lands. Close an issue by hand only when no PR carries it.
- **English** titles, bodies and comments.
- GitHub renders full Markdown — tables, code spans and checklists (`- [ ]`) are fine. Keep bodies
  short: **Why**, current state, what to do, acceptance.
- Commit bodies stay ≤3 lines; detail belongs on the issue.
