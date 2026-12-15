#!/usr/bin/env bash
# Drafts the user-facing release notes for a release:
# web/src/changelog/notes/vYY.M.N.md (format: notes/README.md).
#
# Collects the PRs merged into `development` since the last release tag (their
# titles and descriptions — not CHANGELOG.md, whose upgrade notes must not
# reach a public page) and has Claude write the file in German and English.
# The draft is a starting point: edit it, then commit it with the release prep
# (docs/runbooks/release.md); the release PR is its review.
#
# Usage: scripts/draft-release-notes.sh vYY.M.N [--prompt-only] [--force]
#   --prompt-only  print the prompt instead of calling Claude (paste it into
#                  any model, or write the file by hand)
#   --force        overwrite an existing notes file
#   --since vX.Y.Z --until <ref>
#                  another range than "last release .. origin/development",
#                  to write notes for a past release
#   --date YYYY-MM-DD
#                  the release date; default: the date of the tag $version
#                  if it exists already, else today (Berlin)
#
# Needs: git with tags fetched, gh (logged in), claude (Claude Code CLI).
set -euo pipefail

usage() { sed -n '2,22p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }

version="" prompt_only=false force=false since="" until="" date=""
while [[ $# -gt 0 ]]; do
  arg=$1; shift
  case "$arg" in
    --since) since=${1:?--since needs a tag}; shift ;;
    --until) until=${1:?--until needs a ref}; shift ;;
    --date) date=${1:?--date needs YYYY-MM-DD}; shift ;;
    --prompt-only) prompt_only=true ;;
    --force) force=true ;;
    -h|--help) usage ;;
    v*) version="$arg" ;;
    *) echo "unknown argument: $arg" >&2; usage ;;
  esac
done
[[ "$version" =~ ^v[0-9]{2}\.[0-9]{1,2}\.[0-9]+$ ]] || { echo "need a release version vYY.M.N" >&2; usage; }

root=$(git rev-parse --show-toplevel)
notes_dir="$root/web/src/changelog/notes"
out="$notes_dir/$version.md"
if [[ -e "$out" && "$force" != true && "$prompt_only" != true ]]; then
  echo "$out exists; pass --force to overwrite it" >&2
  exit 1
fi

git fetch --quiet --tags origin development
# A past release keeps its own date; the tag's creation day in Berlin.
if [[ -z "$date" ]] && git rev-parse -q --verify "refs/tags/$version" >/dev/null; then
  date=$(TZ=Europe/Berlin git for-each-ref --format='%(creatordate:format-local:%Y-%m-%d)' "refs/tags/$version")
fi
date=${date:-$(TZ=Europe/Berlin date +%F)}
[[ "$date" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]] || { echo "--date is not YYYY-MM-DD: $date" >&2; exit 2; }
head_ref=${until:-origin/development}
# The last promoted release (no RCs), the same tags git-cliff counts.
last_tag=${since:-$(git tag -l 'v*' --sort=-v:refname --merged "$head_ref" --no-contains "$head_ref" | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -1)}
[[ -n "$last_tag" ]] || { echo "no release tag found below $head_ref" >&2; exit 1; }

# Every PR merge in the range; the gh call below keeps those into development
# (feature PRs), not the development → main release PRs.
prs=$(git log --merges --format=%s "$last_tag..$head_ref" \
  | sed -nE 's/^Merge pull request #([0-9]+) .*/\1/p')
[[ -n "$prs" ]] || { echo "no PRs merged into development since $last_tag" >&2; exit 1; }

# One call for all merged PRs into development (one per PR is slow), then keep
# those whose merge is in the range. Release PRs (development → main) have
# another base and drop out here.
want=$(printf '%s\n' $prs | jq -R 'tonumber' | jq -s .)
changes=$(gh pr list --state merged --base development --limit 500 --json number,title,body \
  | jq -r --argjson want "$want" '
      map(select(.number as $n | $want | index($n))) | sort_by(.number) | .[]
      | "### #\(.number) \(.title)\n\n\(.body)\n"')
grep -q "^### #" <<<"$changes" || { echo "no PRs into development between $last_tag and $head_ref" >&2; exit 1; }

example_file=$(ls "$notes_dir"/v*.md 2>/dev/null | sort -V | tail -1 || true)
example_section=""
if [[ -n "$example_file" ]]; then
  example_section=$(printf '\nThe notes of the latest release, for tone and length:\n\n%s\n' "$(cat "$example_file")")
fi

# read, not $(cat <<EOF): macOS bash 3.2 misparses quotes in a heredoc inside $( ).
IFS= read -r -d '' prompt <<EOF || true
You write the user-facing release notes of JLU RAG, a chat assistant over
document collections ("Themen" / topics) used at a university.

Write the notes file for release $version, released $date.
Output ONLY the file content, nothing before or after it, in exactly this
format:

---
date: YYYY-MM-DD
title.de: <one line>
title.en: <one line>
---

<!-- de -->

<German body>

<!-- en -->

<English body>

Rules:
- Readers are students and staff, not developers. Say what they can do now
  that they could not before, and where to find it in the app.
- Only changes a user notices. Leave out refactors, tests, CI, docs, internal
  APIs, admin-only and operator details, migrations, security fixes and
  dependency bumps. If nothing user-visible changed, write one short honest
  paragraph about reliability and speed.
- The title is one line, at most ~60 characters, naming the most important
  change. It is also the body of the in-app notification.
- Body: two to four sentences, then bullets for further changes. Markdown, no
  headings, no links, no PR or issue numbers, no version numbers.
- German uses "du", plain everyday words; English says the same, naturally.
- Use the app's names for things: Themen/topics, Entdecken/Discover,
  Dateien/Files, Benachrichtigungen/notifications, Übersetzung/Translation.
$example_section

The pull requests merged since $last_tag (titles and descriptions by the
developers; much of it is technical — translate it, do not copy it):

$changes
EOF

if [[ "$prompt_only" == true ]]; then
  printf '%s\n' "$prompt"
  exit 0
fi

command -v claude >/dev/null || { echo "claude CLI not found; use --prompt-only" >&2; exit 1; }
printf '%s\n' "$prompt" | claude -p --output-format text > "$out.tmp"
# Keep only the file itself if the model wrapped it in a code fence.
sed -E '/^```/d' "$out.tmp" > "$out" && rm -f "$out.tmp"
echo "Draft written: ${out#"$root"/}"
echo "Edit it, then check it parses: (cd web && npx vitest run src/changelog)"
