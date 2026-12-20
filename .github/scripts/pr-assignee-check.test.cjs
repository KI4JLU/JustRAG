'use strict';
// node --test .github/scripts/*.test.cjs
const test = require('node:test');
const assert = require('node:assert/strict');
const check = require('./pr-assignee-check.cjs');

async function run(pr, { reread = true } = {}) {
  const out = { failed: null };
  const full = { number: 1, user: { type: 'User', login: 'a' }, assignees: [], ...pr };
  const github = {
    rest: {
      pulls: {
        get: async () => {
          if (!reread) throw new Error('offline');
          return { data: full };
        },
      },
    },
  };
  const core = { setFailed: (m) => (out.failed = m), info() {}, warning() {} };
  await check({ github, context: { repo: { owner: 'o', repo: 'r' }, payload: { pull_request: full } }, core });
  return out;
}

test('no assignee fails, also for drafts', async () => {
  assert.match((await run({})).failed, /no assignee/);
  assert.match((await run({ draft: true })).failed, /no assignee/);
});

test('an assignee passes', async () => {
  assert.equal((await run({ assignees: [{ login: 'x' }] })).failed, null);
});

test('bots are exempt', async () => {
  assert.equal((await run({ user: { type: 'Bot', login: 'dependabot[bot]' } })).failed, null);
});

test('falls back to the payload when the PR cannot be re-read', async () => {
  assert.equal((await run({ assignees: [{ login: 'x' }] }, { reread: false })).failed, null);
  assert.match((await run({}, { reread: false })).failed, /no assignee/);
});
