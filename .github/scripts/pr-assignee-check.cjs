// Required check "PR assignee": every PR has at least one assignee, so the
// board and the reviewers know whose it is. Called from
// .github/workflows/atlas-board-sync.yml (job `assignee`). Bots are exempt.
// Drafts need one too.

'use strict';

module.exports = async ({ github, context, core }) => {
  const { owner, repo } = context.repo;
  let pr = context.payload.pull_request;
  try {
    // Live: the event payload can be older than the last assignment.
    ({ data: pr } = await github.rest.pulls.get({ owner, repo, pull_number: pr.number }));
  } catch (e) {
    core.warning(`PR not re-read, using the event payload: ${e.message}`);
  }
  if (pr.user?.type === 'Bot') return core.info(`Bot PR (${pr.user.login}), exempt.`);
  if ((pr.assignees ?? []).length > 0) return core.info('Has an assignee.');
  core.setFailed('This PR has no assignee. Assign it (sidebar, or `gh pr edit <n> --add-assignee @me`).');
};
