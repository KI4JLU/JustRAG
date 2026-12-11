#!/bin/bash
# PostToolUse hook (matcher Bash|EnterWorktree): reminds Claude to start the
# per-worktree preview after a worktree is created, and to free its slot after
# one is removed. Silent for every other command.
P="$(cd "$(dirname "$0")" && pwd -P)/preview.sh"
input=$(cat)
tool=$(printf '%s' "$input" | jq -r '.tool_name // empty' 2>/dev/null)
cmd=$(printf '%s' "$input" | jq -r '.tool_input.command // empty' 2>/dev/null)

case "$tool" in
  EnterWorktree) kind=start ;;
  Bash)
    case "$cmd" in
      *"worktree add"*) kind=start ;;
      *"worktree remove"* | *"worktree prune"*) kind=stop ;;
      *) exit 0 ;;
    esac
    ;;
  *) exit 0 ;;
esac

if [ "$kind" = start ]; then
  msg="A git worktree was just created. If it is a JustRAG worktree (not the design system), follow the jlurag-preview skill: run \`$P up <worktree path>\` now and give the developer the web URL it prints."
else
  msg="A git worktree was just removed. Run \`$P gc\` to stop its preview processes and free the slot (next time, \`$P down <worktree>\` before removing it)."
fi
jq -n --arg c "$msg" '{hookSpecificOutput: {hookEventName: "PostToolUse", additionalContext: $c}}'
