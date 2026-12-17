// Required check "Atlas issue link": a PR into development or main names its
// planning issue in KI4JLU/Atlas, or says why there is none. Called from
// .github/workflows/atlas-board-sync.yml (job `link`).
//
//   Closes KI4JLU/Atlas#123        last PR of the issue
//   Refs KI4JLU/Atlas#123          partial work
//   No planning issue: <reason>    nothing to plan; the PR becomes its own card
//
// One of the two kinds, not both. Exempt: the release PR (development -> main,
// from a branch of this repo) and PRs by bots. Drafts pass with a notice and
// are checked again once they are ready for review.
//
// A named issue must exist in Atlas. That lookup needs the sync App's token;
// a PR from outside the team is checked for wording only, so it can't probe
// the private repo. A PR from the team fails when the lookup is unavailable.
// Logs carry issue and PR numbers only, never Atlas titles: this repo's Action
// logs are public and Atlas is private.

'use strict';

const { parseRefs, parseNoIssue, trusted } = require('./atlas-board-sync.cjs');

const ATLAS = { owner: 'KI4JLU', repo: 'Atlas' };

const HOWTO =
  'Name the planning issue in the PR description: "Closes KI4JLU/Atlas#123" on the last PR of an issue, ' +
  '"Refs KI4JLU/Atlas#123" for partial work. No issue for this change? Write "No planning issue: <reason>" ' +
  'on a line of its own (the PR then gets its own card on the board).';

module.exports = async ({ github, context, core }) => {
  const { owner, repo } = context.repo;
  // Read the PR live: the event payload can be older than the last edit.
  let pr = context.payload.pull_request;
  try {
    ({ data: pr } = await github.rest.pulls.get({ owner, repo, pull_number: pr.number }));
  } catch (e) {
    core.warning(`PR not re-read, using the event payload: ${e.message}`);
  }
  const own = `${owner}/${repo}`;

  if (pr.base.ref === 'main' && pr.head.ref === 'development' && pr.head.repo?.full_name === own) {
    return core.info('Release PR, exempt.');
  }
  if (pr.user?.type === 'Bot') return core.info(`Bot PR (${pr.user.login}), exempt.`);

  const refs = parseRefs(pr.body);
  const reason = parseNoIssue(pr.body);
  if (refs.size > 0 && reason !== null) {
    return core.setFailed('This PR names an issue and says "No planning issue". Keep one of the two.');
  }
  if (refs.size === 0 && reason === null) {
    if (pr.draft) return core.notice(`Draft: name a planning issue or "No planning issue: <reason>" before it is ready. ${HOWTO}`);
    return core.setFailed(`This PR names no planning issue. ${HOWTO}`);
  }
  if (refs.size === 0) return core.info('Opted out, no issue to look up.');
  if (pr.draft) return core.info('Draft: issue numbers are checked once it is ready for review.');

  if (!trusted(pr, own)) return core.info('Wording is fine; issues of outside PRs are not looked up.');
  if (process.env.VERIFY !== 'true') {
    return core.setFailed('The Atlas sync App is not configured for this repository, so the issue cannot be checked.');
  }
  const missing = [];
  for (const number of refs.keys()) {
    try {
      const { data } = await github.rest.issues.get({ ...ATLAS, issue_number: number });
      if (data.pull_request) missing.push(`Atlas#${number} is a pull request, not an issue`);
    } catch (e) {
      if (e.status !== 404) throw e;
      missing.push(`Atlas#${number} does not exist`);
    }
  }
  if (missing.length > 0) return core.setFailed(`${missing.join('; ')}. Check the number in the PR description.`);
  core.info(`Names ${[...refs.keys()].map((n) => `Atlas#${n}`).join(', ')}.`);
};
