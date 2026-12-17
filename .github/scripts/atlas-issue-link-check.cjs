// Required check "Atlas issue link": a PR into development or main names its
// planning issue in KI4JLU/Atlas, or says why there is none. Called from
// .github/workflows/atlas-board-sync.yml (job `link`).
//
//   Closes KI4JLU/Atlas#123        last PR of the issue
//   Refs KI4JLU/Atlas#123          partial work
//   No planning issue: <reason>    nothing to plan; the PR becomes its own card
//
// Exempt: the release PR (development -> main), PRs by bots, and drafts (they
// pass with a notice and are checked again once they are ready for review).
//
// A named issue must exist in Atlas. That lookup needs the sync App's token;
// without it, or for a PR from outside the team, only the wording is checked.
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
  const pr = context.payload.pull_request;
  const { owner, repo } = context.repo;
  const verify = process.env.VERIFY === 'true' && trusted(pr, `${owner}/${repo}`);

  if (pr.base.ref === 'main' && pr.head.ref === 'development') return core.info('Release PR, exempt.');
  if (pr.user?.type === 'Bot') return core.info(`Bot PR (${pr.user.login}), exempt.`);

  const refs = parseRefs(pr.body);
  const reason = parseNoIssue(pr.body);
  if (refs.size === 0 && reason === null) {
    if (pr.draft) return core.notice(`Draft: name a planning issue or "No planning issue: <reason>" before it is ready. ${HOWTO}`);
    return core.setFailed(`This PR names no planning issue. ${HOWTO}`);
  }

  if (!verify) return core.info('Wording is fine; issue lookup skipped.');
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
  core.info(`Names ${[...refs.keys()].map((n) => `Atlas#${n}`).join(', ') || 'no issue (opted out)'}.`);
};
