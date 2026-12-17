'use strict';
// node --test .github/scripts/*.test.cjs
const test = require('node:test');
const assert = require('node:assert/strict');
const check = require('./atlas-issue-link-check.cjs');
const { parseNoIssue } = require('./atlas-board-sync.cjs');

function run(pr, { issues = {}, verify = 'true' } = {}) {
  const out = { failed: null, notices: [], infos: [] };
  process.env.VERIFY = verify;
  const github = {
    rest: {
      issues: {
        get: async ({ issue_number }) => {
          if (!(issue_number in issues)) throw Object.assign(new Error('nf'), { status: 404 });
          return { data: issues[issue_number] };
        },
      },
    },
  };
  const core = {
    setFailed: (m) => (out.failed = m),
    notice: (m) => out.notices.push(m),
    info: (m) => out.infos.push(m),
  };
  const context = {
    repo: { owner: 'KI4JLU', repo: 'JustRAG' },
    payload: {
      pull_request: {
        base: { ref: 'development' },
        head: { ref: 'feat/x', repo: { full_name: 'KI4JLU/JustRAG' } },
        user: { type: 'User', login: 'someone' },
        draft: false,
        body: '',
        ...pr,
      },
    },
  };
  return check({ github, context, core }).then(() => out);
}

test('no reference fails', async () => {
  const out = await run({ body: 'Summary only' });
  assert.match(out.failed, /names no planning issue/);
});

test('template placeholder and commented example do not count', async () => {
  const out = await run({ body: '<!-- No planning issue: <reason> -->\nCloses KI4JLU/Atlas#\nNo planning issue: <reason>' });
  assert.match(out.failed, /names no planning issue/);
});

test('Closes and Refs pass when the issue exists', async () => {
  const out = await run({ body: 'Closes KI4JLU/Atlas#12\nRefs KI4JLU/Atlas#13' }, { issues: { 12: {}, 13: {} } });
  assert.equal(out.failed, null);
});

test('unknown issue fails', async () => {
  const out = await run({ body: 'Refs KI4JLU/Atlas#999' }, { issues: {} });
  assert.match(out.failed, /Atlas#999 does not exist/);
});

test('a PR number is not an issue', async () => {
  const out = await run({ body: 'Refs KI4JLU/Atlas#5' }, { issues: { 5: { pull_request: {} } } });
  assert.match(out.failed, /is a pull request/);
});

test('no planning issue with a reason passes', async () => {
  const out = await run({ body: 'No planning issue: typo in the runbook' });
  assert.equal(out.failed, null);
});

test('draft passes with a notice', async () => {
  const out = await run({ body: '', draft: true });
  assert.equal(out.failed, null);
  assert.equal(out.notices.length, 1);
});

test('release PR and bots are exempt', async () => {
  assert.equal((await run({ base: { ref: 'main' }, head: { ref: 'development' } })).failed, null);
  assert.equal((await run({ user: { type: 'Bot', login: 'dependabot[bot]' } })).failed, null);
});

test('a hotfix branch into main is not exempt', async () => {
  const out = await run({ base: { ref: 'main' }, head: { ref: 'hotfix/x', repo: { full_name: 'KI4JLU/JustRAG' } } });
  assert.match(out.failed, /names no planning issue/);
});

test('without the App token only the wording is checked', async () => {
  const out = await run({ body: 'Refs KI4JLU/Atlas#999' }, { verify: 'false' });
  assert.equal(out.failed, null);
});

test('parseNoIssue wants a real reason on its own line', () => {
  assert.equal(parseNoIssue('No planning issue: ci cleanup'), 'ci cleanup');
  assert.equal(parseNoIssue('see No planning issue: x'), null);
  assert.equal(parseNoIssue('No planning issue:'), null);
});
