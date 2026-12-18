import { describe, it, expect } from 'vitest';
import type { KbCapabilities, KnowledgeBase } from '../types';
import { kbSourceRights, chatSourceSelection, canRenameKb, hasKbAdminRole, kbEffectiveRole, kbHeldRole, kbRequiresJoin, kbSuperadminElevated, splitKbsByOwnership, topicReleasedSince } from './kbAccess';

type KbShape = Pick<KnowledgeBase, 'myRole' | 'isGlobal' | 'visibility'>;

const privateKb: KbShape = { visibility: 'private', isGlobal: false };
const publicKb: KbShape = { visibility: 'public', isGlobal: true };

describe('hasKbAdminRole', () => {
  it('grants a superadmin without any kb_members row (ladder rule 1)', () => {
    expect(hasKbAdminRole({ ...privateKb }, 'superadmin')).toBe(true);
  });

  it.each(['admin', 'owner'] as const)('grants an explicit %s row (rule 3)', (role) => {
    expect(hasKbAdminRole({ ...privateKb, myRole: role }, 'user')).toBe(true);
  });

  it.each(['edit', 'view'] as const)('refuses an explicit %s row on a private KB (rule 3)', (role) => {
    expect(hasKbAdminRole({ ...privateKb, myRole: role }, 'admin')).toBe(false);
  });

  it('grants a system admin on a PUBLIC KB with no row (rule 2)', () => {
    expect(hasKbAdminRole({ ...publicKb }, 'admin')).toBe(true);
  });

  it('refuses a system admin on a PRIVATE KB with no row — rule 2 needs a public KB', () => {
    expect(hasKbAdminRole({ ...privateKb }, 'admin')).toBe(false);
  });

  // Oracle: kbaccess.ResolveRole — on a public KB a system admin holds the
  // higher of their row and the admin rung, so the view row a join writes
  // (or an edit row) keeps them managing the topic.
  it.each(['view', 'edit'] as const)('keeps a system admin with a %s row on a PUBLIC KB at admin (rule 2 before 3)', (role) => {
    expect(hasKbAdminRole({ ...publicKb, myRole: role }, 'admin')).toBe(true);
  });

  it('refuses a plain user with an edit row on a public KB', () => {
    expect(hasKbAdminRole({ ...publicKb, myRole: 'edit' }, 'user')).toBe(false);
  });

  it('refuses a plain user on a published public KB (rule 4 yields view, not admin)', () => {
    expect(hasKbAdminRole({ ...publicKb }, 'user')).toBe(false);
  });
});

// Oracle: GET /api/kb/{id}'s effectiveRole is kbaccess.EffectiveRole itself, so it wins over the row
// mirror — it also covers the rung the mirror cannot see, a system admin on a shared private topic (#333).
describe('hasKbAdminRole with the server-resolved role', () => {
  it('admits a system admin the server resolved to admin on a shared private topic', () => {
    expect(hasKbAdminRole({ ...privateKb, effectiveRole: 'admin' }, 'admin')).toBe(true);
  });

  it('trusts a lower server role over the system-role shortcut', () => {
    expect(hasKbAdminRole({ ...publicKb, effectiveRole: 'view' }, 'admin')).toBe(false);
  });

  it('still refuses a preview row', () => {
    expect(hasKbAdminRole({ ...privateKb, effectiveRole: 'owner', previewRole: 'view' }, 'superadmin')).toBe(false);
  });
});

// Oracle: kbaccess.RequiresJoin — a published public topic without a
// kb_members row takes a join, whatever the system role (the KB row carries no
// system role; a system admin's row reads the same as anyone's).
describe('kbRequiresJoin', () => {
  const published = { ...publicKb, isPublished: true };
  it('requires a join on a published public topic without a row', () => {
    expect(kbRequiresJoin({ ...published, myRole: undefined })).toBe(true);
  });
  it('requires a join of a system admin too, whose resolved role is admin', () => {
    const sysAdminRow: Pick<KnowledgeBase, 'myRole' | 'isGlobal' | 'visibility' | 'isPublished' | 'effectiveRole' | 'roleOrigin'> =
      { ...published, effectiveRole: 'admin', roleOrigin: 'systemAdmin' };
    expect(kbRequiresJoin(sysAdminRow)).toBe(true);
  });
  it('requires none once joined (a view row)', () => {
    expect(kbRequiresJoin({ ...published, myRole: 'view' })).toBe(false);
  });
  it('requires none on a staged or private topic, nor in a preview', () => {
    expect(kbRequiresJoin({ ...publicKb, isPublished: false, myRole: undefined })).toBe(false);
    expect(kbRequiresJoin({ ...privateKb, myRole: undefined })).toBe(false);
    expect(kbRequiresJoin({ ...published, myRole: undefined, previewRole: 'view' })).toBe(false);
  });
});

describe('canRenameKb', () => {
  it('grants the owner of a private KB', () => {
    expect(canRenameKb({ ...privateKb, myRole: 'owner' }, 'user')).toBe(true);
  });

  it('grants a superadmin without any kb_members row', () => {
    expect(canRenameKb({ ...privateKb }, 'superadmin')).toBe(true);
  });

  it.each(['admin', 'edit', 'view'] as const)('denies a private-KB %s member', (role) => {
    expect(canRenameKb({ ...privateKb, myRole: role }, 'user')).toBe(false);
  });

  it('denies a private-KB admin member even with system role admin', () => {
    expect(canRenameKb({ ...privateKb, myRole: 'admin' }, 'admin')).toBe(false);
  });

  it('grants a system admin on a public KB', () => {
    expect(canRenameKb({ ...publicKb }, 'admin')).toBe(true);
  });

  it('grants a system admin on a public KB even when they hold an admin member row', () => {
    expect(canRenameKb({ ...publicKb, myRole: 'admin' }, 'admin')).toBe(true);
  });

  it('denies a public-KB admin member without a system admin role', () => {
    expect(canRenameKb({ ...publicKb, myRole: 'admin' }, 'user')).toBe(false);
  });

  it('denies a public-KB viewer', () => {
    expect(canRenameKb({ ...publicKb }, 'user')).toBe(false);
  });

  it('denies when the KB is absent', () => {
    expect(canRenameKb(null, 'superadmin')).toBe(false);
    expect(canRenameKb(undefined, 'superadmin')).toBe(false);
  });
});

/* ---------------------------------------------------------------------------
 * `splitKbsByOwnership` — the predicate the three-view visibility model rests
 * on, and until now the only exported function in this module with no test.
 *
 * ORACLE: the model as the developer stated it (18.09.2026), written out on the
 * function's own doc block:
 *   „Mein Wissen"      = mine, INCLUDING the ones I own and have shared out
 *   „Geteiltes Wissen" = what others shared with me, and nothing of mine
 *   „Entdecken"        = global topics, owned by the system
 * These assert the first two. The third is not this function's to enforce — a
 * published topic is filtered out server-side by `WHERE kb.visibility =
 * 'private'` — so the case below pins the CONSEQUENCE of that split instead:
 * given a row that should never arrive, the ex-owner lands in the shared list.
 * That is the failure the server-side filter exists to prevent, recorded here
 * so a future change that drops the filter has a test explaining what breaks.
 * ------------------------------------------------------------------------- */
describe('splitKbsByOwnership', () => {
  it('keeps a topic I own but have shared in the owned list', () => {
    // memberCount > 1 is what "shared out" looks like; `myRole` is untouched
    // by sharing, and `myRole` is the only thing the split reads.
    const sharedOut = { myRole: 'owner' as const, memberCount: 5 };
    const { ownedKbs, sharedKbs } = splitKbsByOwnership([sharedOut]);

    expect(ownedKbs).toEqual([sharedOut]);
    // The half that a "more than one member means shared" rule gets wrong.
    expect(sharedKbs).toEqual([]);
  });

  it.each(['admin', 'edit', 'view'] as const)(
    'puts a topic shared with me at %s in the shared list',
    (role) => {
      const shared = { myRole: role };
      const { ownedKbs, sharedKbs } = splitKbsByOwnership([shared]);

      expect(sharedKbs).toEqual([shared]);
      expect(ownedKbs).toEqual([]);
    },
  );

  it('treats a row with no membership as shared, never as owned', () => {
    // A system admin curating a public KB they never joined arrives with no
    // `myRole` at all (see `hasKbAdminRole`). Whatever else that row is, it is
    // not something this user owns — so the default must not be `ownedKbs`.
    const { ownedKbs, sharedKbs } = splitKbsByOwnership([{ myRole: undefined }]);

    expect(ownedKbs).toEqual([]);
    expect(sharedKbs).toHaveLength(1);
  });

  it('partitions — every row lands in exactly one list, in server order', () => {
    const a = { myRole: 'owner' as const };
    const b = { myRole: 'view' as const };
    const c = { myRole: 'owner' as const };
    const { ownedKbs, sharedKbs } = splitKbsByOwnership([a, b, c]);

    expect(ownedKbs).toEqual([a, c]);
    expect(sharedKbs).toEqual([b]);
    expect(ownedKbs.length + sharedKbs.length).toBe(3);
  });

  it('returns two empty lists for an empty input', () => {
    expect(splitKbsByOwnership([])).toEqual({ ownedKbs: [], sharedKbs: [] });
  });
});

// Oracle for the FALLBACK (backend sends no `capabilities`): the backend ladder
// kbaccess.EffectiveRole (internal/kbaccess/middleware.go) followed by the
// edit chain's RequireKBRole("edit") threshold (internal/app/routes.go), which
// an older backend applies to adding and changing sources alike. Each expected
// value below is read off those two by hand — not produced by the helper — so
// a drift in either direction fails. The list, downloads and citations were
// open to every reader before capabilities existed, so they stay on.
describe('kbSourceRights without capabilities (role-ladder fallback)', () => {
  const priv = { visibility: 'private' as const, isGlobal: false, userId: null };
  const pub = { visibility: 'public' as const, isGlobal: true, userId: null };
  const cases: Array<[string, Parameters<typeof kbSourceRights>[0], string | undefined, string | undefined, boolean]> = [
    // [name, kb, systemRole, userId, expected add/manage]
    ['view row on a private KB (rule 2 -> view)', { ...priv, myRole: 'view' }, 'user', 'u1', false],
    ['edit row (rule 2 -> edit)', { ...priv, myRole: 'edit' }, 'user', 'u1', true],
    ['admin row (rule 2 -> admin)', { ...priv, myRole: 'admin' }, 'user', 'u1', true],
    ['owner row (rule 2 -> owner)', { ...priv, myRole: 'owner' }, 'user', 'u1', true],
    ['owner via the legacy kb.userId mirror, no row', { ...priv, userId: 'u1' }, 'user', 'u1', true],
    ['superadmin with no row (rule 1 -> owner)', { ...priv }, 'superadmin', 'u9', true],
    ['superadmin with a view row (rule 1 beats rule 2)', { ...priv, myRole: 'view' }, 'superadmin', 'u9', true],
    ['implicit viewer of a published public KB (rule 4 -> view)', { ...pub }, 'user', 'u1', false],
    ['system admin on a public KB, no row (rule 2 -> admin)', { ...pub }, 'admin', 'u1', true],
    ['system admin with a view row on a public KB (rule 2 beats rule 3: a join does not demote)', { ...pub, myRole: 'view' }, 'admin', 'u1', true],
    ['system admin on a private KB with no row (no rule matches)', { ...priv }, 'admin', 'u1', false],
    ['api-user with no row (not an admin of anything)', { ...priv }, 'api-user', 'u1', false],
    ['api-user with a view row', { ...pub, myRole: 'view' }, 'api-user', 'u1', false],
    ['no user at all', { ...pub }, undefined, undefined, false],
    ['no KB at all (a library chat)', null, 'superadmin', 'u1', false],
  ];
  it.each(cases)('%s', (_name, kb, systemRole, userId, edit) => {
    expect(kbSourceRights(kb, systemRole, userId)).toEqual({
      seeSources: true, addSources: edit, previewSources: true, downloadSources: true, seeCitations: true, manageSources: edit,
    });
  });
});

// Oracle: the backend contract of 2026-10-16 — `capabilities` is the server's
// resolution (kbaccess.CapabilitiesFor) and wins over the client's own ladder,
// field by field: addSources (switchable for viewers and editors) and
// manageSources (fixed: edit and above) are independent of each other.
describe('kbSourceRights with backend capabilities', () => {
  const priv = { visibility: 'private' as const, isGlobal: false, userId: null };
  const caps = (over: Partial<Record<'seeSources' | 'addSources' | 'previewSources' | 'downloadSources' | 'seeCitations' | 'manageSources', boolean>>) => ({
    seeSources: true, addSources: false, previewSources: false, downloadSources: false, seeCitations: false, manageSources: false, ...over,
  });
  it('reads previewSources from the backend, independent of downloadSources', () => {
    const r = kbSourceRights({ ...priv, myRole: 'view' as const, capabilities: caps({ previewSources: true }) }, 'user', 'u1');
    expect(r.previewSources).toBe(true);
    expect(r.downloadSources).toBe(false);
  });
  it('takes the download as the preview gate from a backend that predates previewSources', () => {
    const { previewSources: _drop, ...old } = caps({ downloadSources: true });
    void _drop;
    const r = kbSourceRights({ ...priv, myRole: 'view' as const, capabilities: old as KbCapabilities }, 'user', 'u1');
    expect(r.previewSources).toBe(true);
  });
  it('a viewer allowed to add may add but not manage', () => {
    const r = kbSourceRights({ ...priv, myRole: 'view' as const, capabilities: caps({ addSources: true }) }, 'user', 'u1');
    expect(r.addSources).toBe(true);
    expect(r.manageSources).toBe(false);
  });
  it('an editor denied adding may still manage', () => {
    const r = kbSourceRights({ ...priv, myRole: 'edit' as const, capabilities: caps({ manageSources: true }) }, 'user', 'u1');
    expect(r.addSources).toBe(false);
    expect(r.manageSources).toBe(true);
  });
  it('is not re-derived for a superadmin either', () => {
    expect(kbSourceRights({ ...priv, capabilities: caps({}) }, 'superadmin', 'u1')).toEqual(caps({}));
  });
  it('passes every field through unchanged', () => {
    const c = caps({ seeSources: true, downloadSources: true, seeCitations: true });
    expect(kbSourceRights({ ...priv, capabilities: c })).toEqual(c);
  });
});

// Oracle: the backend contract of 2026-10-16 — selection is no permission of
// its own; whoever sees the source list (capabilities.seeSources) may send a
// selection, whoever does not sends none and is answered from the whole KB.
describe('chatSourceSelection', () => {
  const files = [{ id: 'a', selected: true }, { id: 'b', selected: false }, { id: 'c' }];
  const caps = (seeSources: boolean) => ({ seeSources, addSources: false, previewSources: true, downloadSources: true, seeCitations: true, manageSources: false });
  it('sends the selected ids (selected !== false) when the caller sees the list', () => {
    expect(chatSourceSelection({ capabilities: caps(true) }, files)).toEqual({ canSend: true, selectedFileIds: ['a', 'c'] });
  });
  it('refuses an empty selection when the caller sees the list', () => {
    expect(chatSourceSelection({ capabilities: caps(true) }, [{ id: 'a', selected: false }]).canSend).toBe(false);
  });
  it('keeps the old rule against a backend without capabilities', () => {
    expect(chatSourceSelection({}, files).selectedFileIds).toEqual(['a', 'c']);
    expect(chatSourceSelection({}, []).canSend).toBe(false);
  });
  it('sends no ids, but can send, without the source list — even with no list at all', () => {
    expect(chatSourceSelection({ capabilities: caps(false) }, files)).toEqual({ canSend: true });
    expect(chatSourceSelection({ capabilities: caps(false) }, [])).toEqual({ canSend: true });
  });
});

// Oracle: the server's resolution (kbaccess.ResolveRole) — a superadmin
// resolves to owner with origin 'superadmin' on every topic, so the label must
// come from the role they hold, while the acting role keeps the elevation.
describe('kbHeldRole / kbEffectiveRole', () => {
  const superadmin = { effectiveRole: 'owner', roleOrigin: 'superadmin' } as const;

  it.each(['view', 'edit', 'admin'] as const)('holds a superadmin\'s %s row, elevated, acting as owner', (role) => {
    const kb = { ...privateKb, ...superadmin, myRole: role };
    expect(kbHeldRole(kb)).toBe(role);
    expect(kbSuperadminElevated(kb)).toBe(true);
    expect(kbEffectiveRole(kb)).toBe('owner');
  });

  it('holds a superadmin\'s own topic as owner, not elevated', () => {
    const kb = { ...privateKb, ...superadmin, myRole: 'owner' as const };
    expect(kbHeldRole(kb)).toBe('owner');
    expect(kbSuperadminElevated(kb)).toBe(false);
  });

  it('holds the viewer role of a published public topic for a superadmin without a row', () => {
    const kb = { ...publicKb, ...superadmin, isPublished: true };
    expect(kbHeldRole(kb)).toBe('view');
    expect(kbSuperadminElevated(kb)).toBe(true);
    expect(kbEffectiveRole(kb)).toBe('owner');
  });

  it('holds no role for a superadmin without a row on a private or staged public topic', () => {
    for (const kb of [{ ...privateKb, ...superadmin }, { ...publicKb, ...superadmin, isPublished: false }]) {
      expect(kbHeldRole(kb)).toBeNull();
      expect(kbSuperadminElevated(kb)).toBe(true);
      expect(kbEffectiveRole(kb)).toBe('owner');
    }
  });

  it('holds the server resolution for everyone else, never elevated', () => {
    const cases = [
      [{ ...publicKb, effectiveRole: 'admin', roleOrigin: 'systemAdmin' }, 'admin'],
      [{ ...publicKb, effectiveRole: 'view', roleOrigin: 'public', isPublished: true }, 'view'],
      [{ ...privateKb, effectiveRole: 'edit', roleOrigin: 'member', myRole: 'edit' }, 'edit'],
    ] as const;
    for (const [kb, role] of cases) {
      expect(kbHeldRole(kb)).toBe(role);
      expect(kbSuperadminElevated(kb)).toBe(false);
    }
  });

  it('holds the previewed role in a preview, whoever looks', () => {
    const kb = { ...privateKb, ...superadmin, myRole: 'owner' as const, previewRole: 'view' as const };
    expect(kbHeldRole(kb)).toBe('view');
    expect(kbSuperadminElevated(kb)).toBe(false);
    expect(kbEffectiveRole(kb)).toBe('view');
  });
});

describe('topicReleasedSince', () => {
  const released = { isPublished: true, republishedAt: '2026-12-17T12:00:00Z' };
  const at = (createdAt?: string) => ({ createdAt });
  it.each([
    ['a chat last used before the release', released, at('2026-12-17T11:59:59Z'), true],
    ['a chat used since', released, at('2026-12-17T12:00:01Z'), false],
    ['an empty chat', released, undefined, false],
    ['a topic that was never offline', { isPublished: true }, at('2026-12-17T11:00:00Z'), false],
    ['a topic that is offline again', { ...released, isPublished: false }, at('2026-12-17T11:00:00Z'), false],
    ['no topic', null, at('2026-12-17T11:00:00Z'), false],
  ])('%s', (_name, kb, last, expected) => {
    expect(topicReleasedSince(kb, last)).toBe(expected);
  });
});
