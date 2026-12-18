import type { FileEntry, KbCapabilities, KbRole, KnowledgeBase, Message } from '../types';

/**
 * Whether the caller's EFFECTIVE role on `kb` is admin or better.
 *
 * Mirrors kbaccess.EffectiveRole (go-backend/internal/kbaccess/middleware.go),
 * truncated at the admin threshold — rules 4 and 5 only ever yield view or
 * nothing, so they are both "false" here:
 *
 *   1. system role superadmin        -> owner
 *   2. public KB + system role admin -> admin (owner with an owner row)
 *   3. a kb_members row              -> that role
 *
 * Where the response carries `effectiveRole` (the server's resolution), that answer wins: the
 * server also makes a system admin admin of a SHARED topic, which a row alone does not show.
 *
 * Rule 2 must stay ahead of rule 3, exactly as on the server: a system admin
 * who joined a public topic holds a `view` row (myRole 'view'), and that row
 * must not demote them — they keep managing the topic after joining.
 *
 * Rule 2 is not redundant. `kb.myRole` is the RAW kb_members row (see
 * kbMembershipCols in internal/kb/store_pg.go), not the resolved role, so a
 * system admin curating a public KB arrives here with no myRole (not joined)
 * or 'view' (joined) while the server grants them admin.
 */
export function hasKbAdminRole(kb: Pick<KnowledgeBase, 'myRole' | 'isGlobal' | 'visibility' | 'previewRole' | 'effectiveRole'>, systemRole?: string): boolean {
  // A preview row is the previewed role's (view or edit), whoever looks.
  if (kb.previewRole) return false;
  // The server's own resolution, where the response carries it (GET /api/kb/{id}): it also knows
  // the rungs this mirror cannot see from a row, such as a system admin on a shared topic.
  if (kb.effectiveRole) return kb.effectiveRole === 'admin' || kb.effectiveRole === 'owner';
  if (systemRole === 'superadmin') return true;
  if ((kb.isGlobal || kb.visibility === 'public') && systemRole === 'admin') return true;
  return kb.myRole === 'admin' || kb.myRole === 'owner';
}

/**
 * Whether the caller may open „Thema-Einstellungen" (Verhalten, Rollen &
 * Rechte, Mitglieder) — and with it every entry point into it: the gear in the
 * topic header and „Teilen" on the topic cards, which opens the Mitglieder
 * section. All three sections write through admin-gated routes (PATCH
 * /api/kb/{id} and /members on kbAdminChain), so this is hasKbAdminRole plus
 * the legacy owner column for a row that arrives without myRole.
 */
export function canOpenKbTopicSettings(
  kb: Pick<KnowledgeBase, 'userId' | 'myRole' | 'isGlobal' | 'visibility' | 'previewRole' | 'effectiveRole'>,
  systemRole?: string,
  userId?: string,
): boolean {
  if (kb.previewRole) return false;
  return (!!userId && kb.userId === userId) || hasKbAdminRole(kb, systemRole);
}

/**
 * hasKbEditRole: whether the caller's EFFECTIVE role on `kb` is edit or better
 * — the threshold of the backend's edit chain (RequireKBRole("edit") in
 * internal/app/routes.go). It is only the FALLBACK of kbSourceRights' add and
 * manage rights, for a backend that sends no `capabilities` yet; there the
 * edit chain still gates adding and changing sources alike.
 *
 * Same ladder as hasKbAdminRole, truncated at edit instead of admin:
 *
 *   1. system role superadmin        -> owner
 *   2. public KB + system role admin -> admin, whatever their row
 *   3. a kb_members row              -> that role (view fails, the rest pass)
 *   4. anything else (implicit viewer of a published KB, no row) -> false
 *
 * `userId` covers the legacy owner-mirror column (`kb.userId`), the same
 * owner check ChatView makes next to hasKbAdminRole.
 */
function hasKbEditRole(
  kb: Pick<KnowledgeBase, 'myRole' | 'isGlobal' | 'visibility' | 'userId' | 'previewRole'>,
  systemRole?: string,
  userId?: string,
): boolean {
  if (kb.previewRole) return kb.previewRole === 'edit';
  if (systemRole === 'superadmin') return true;
  if (userId != null && kb.userId === userId) return true;
  if ((kb.isGlobal || kb.visibility === 'public') && systemRole === 'admin') return true;
  return !!kb.myRole && kb.myRole !== 'view';
}

/**
 * kbSourceRights: what the caller may do with `kb`'s sources — the single
 * answer every source control in the UI reads (sidebar, rail, chat answers,
 * search). The UI rule (2026-10-16): a control the caller cannot use is not
 * rendered at all, never shown disabled.
 *
 * The answer is the backend's `capabilities` — its own resolution of role +
 * the KB's viewer/editor flags (kbaccess.CapabilitiesFor), so the two cannot
 * drift. It is a pyramid the backend already resolves; the UI only reads it:
 *
 *   level 1, independent:  seeSources (the source list, and with it the
 *                          selection), seeCitations (an answer's citations)
 *   level 2, need the list: previewSources (the in-app preview),
 *                          downloadSources (download; includes the preview),
 *                          addSources (create a source of any kind),
 *                          manageSources (change, sync, pause, delete, retry)
 *
 * Against a backend that predates capabilities, today's behaviour: list,
 * downloads and citations for everyone, adding and managing on the edit-role
 * ladder. Without a KB (a library chat has none) the same fallback, minus
 * add/manage. Like the other helpers here this only decides whether to offer
 * a control; the server enforces it.
 */
export function kbSourceRights(
  kb: Pick<KnowledgeBase, 'myRole' | 'isGlobal' | 'visibility' | 'userId' | 'capabilities' | 'previewRole'> | null | undefined,
  systemRole?: string,
  userId?: string,
): KbCapabilities {
  if (kb?.capabilities) {
    // A backend that predates previewSources: the download was the preview's gate.
    const caps = kb.capabilities;
    return caps.previewSources === undefined ? { ...caps, previewSources: caps.downloadSources } : caps;
  }
  const edit = kb != null && hasKbEditRole(kb, systemRole, userId);
  return { seeSources: true, addSources: edit, previewSources: true, downloadSources: true, seeCitations: true, manageSources: edit };
}

/**
 * unlistableKbId: the id of `kb` when the caller may not see its source lists
 * (capabilities.seeSources off), else null. The list fetchers (files, RSS,
 * Confluence, git) and every poll built on them skip the request for that id
 * and hold an empty list instead — the backend would answer 403 and the UI
 * shows no list there anyway. Without capabilities (an older backend) nothing
 * is skipped. A primitive on purpose, so it can sit in a hook's deps.
 */
export function unlistableKbId(kb: Pick<KnowledgeBase, 'id' | 'capabilities'> | null | undefined): string | null {
  return kb?.capabilities && !kb.capabilities.seeSources ? kb.id : null;
}

/**
 * chatSourceSelection decides what a chat turn sends about the source
 * selection, and whether it can be sent at all.
 *
 * Selecting sources is not a permission of its own: whoever sees the source
 * list may narrow the turn to a selection, whoever does not see it cannot
 * (backend contract 2026-10-16 — `capabilities.selectSources` is gone). So a
 * caller without `capabilities.seeSources` sends no `selectedFileIds` and the
 * turn always goes out, answered from the whole KB — it cannot depend on the
 * sidebar list, which such a caller cannot load (an empty list is not "nothing
 * selected").
 *
 * With the list (or from a backend that predates capabilities) the old rule
 * holds: at least one selected source, and their ids are sent.
 */
export function chatSourceSelection(
  kb: Pick<KnowledgeBase, 'capabilities'> | null | undefined,
  files: readonly Pick<FileEntry, 'id' | 'selected'>[],
): { canSend: boolean; selectedFileIds?: string[] } {
  if (kb?.capabilities && !kb.capabilities.seeSources) return { canSend: true };
  const selectedFileIds = files.filter(f => f.selected !== false).map(f => f.id);
  return { canSend: selectedFileIds.length > 0, selectedFileIds };
}

/**
 * canRenameKb is the client-side twin of kbaccess.CanRename (the gate on the
 * `name` field of PATCH /api/kb/{id}). Renaming is stricter than the KB role
 * admin that governs the rest of that endpoint:
 *
 *   - private KB: only the owner (superadmin resolves to owner)
 *   - public KB (no owner): only a system admin / superadmin
 *
 * A kb_members admin row alone — curator, demoted ex-owner — is never enough,
 * on either kind of KB. Like the other helpers here this only decides
 * whether to offer the control; the server enforces the same rule.
 */
export function canRenameKb(
  kb: Pick<KnowledgeBase, 'myRole' | 'isGlobal' | 'visibility'> | null | undefined,
  systemRole?: string,
): boolean {
  if (kb == null) return false;
  if (systemRole === 'superadmin') return true;
  if (kb.isGlobal || kb.visibility === 'public') return systemRole === 'admin';
  return kb.myRole === 'owner';
}

/**
 * The owned / shared split of `GET /api/kb`.
 *
 * `GET /api/kb` returns every PRIVATE KB the caller holds a `kb_members` row
 * for, and each row carries `myRole` (the raw membership, see `kbMembershipCols`
 * in `internal/kb/store_pg.go`). Splitting it on the client rather than adding a
 * second endpoint keeps the overview at one request: a KB I own is mine,
 * anything else reached me because somebody shared it.
 *
 * It lives here, and not inline in a view, because there are TWO call sites —
 * `MyTopicsView` and `SharedTopicsView` — and the predicate is invertible in a
 * way that reads the same either way round. One definition means the two lists
 * cannot disagree about what „shared" is; two inline copies could, silently and
 * in opposite directions.
 *
 * ===========================================================================
 * THE VISIBILITY MODEL THE THREE VIEWS IMPLEMENT (developer ruling, 18.09.2026)
 * ===========================================================================
 *
 * „Mein Wissen"      topics that belong to me — INCLUDING the ones I own and
 *                    have shared with somebody. Sharing grants another person a
 *                    `kb_members` row; it does not touch mine, so `myRole` stays
 *                    `owner` and the topic stays here. A shared-out topic does
 *                    NOT move and does NOT appear twice.
 *
 * „Geteiltes Wissen" topics OTHERS shared with me. Strictly the complement:
 *                    every row whose `myRole` is not `owner`. My own shared
 *                    topics are absent by construction, which is the half a
 *                    naive „show everything with more than one member" would
 *                    get wrong.
 *
 * „Entdecken"        global topics. Promotion TRANSFERS OWNERSHIP TO THE SYSTEM:
 *                    `kbvisibility.Publish` sets `visibility='public'`, demotes
 *                    the owner's `kb_members` row from `owner` to `admin` — the
 *                    maintainer — and NULLs `knowledge_bases.user_id`, all in
 *                    one transaction (`internal/kbvisibility/store_pg.go`).
 *
 * WHY A PROMOTED TOPIC LEAVES BOTH LISTS ABOVE, AND WHY THIS FUNCTION IS NOT
 * WHAT REMOVES IT. `GET /api/kb` filters `WHERE kb.visibility = 'private'`
 * (`internal/kb/store_pg.go`), so a published topic is not in `kbs` at all and
 * never reaches this split. That matters for the ex-owner in particular: they
 * still hold a membership row, now `admin`, so WITHOUT the server-side filter
 * they would land in `sharedKbs` and the topic would show up under „Geteiltes
 * Wissen" — a topic the system owns, listed as something a person shared. The
 * filter is the guard; this function must never grow a visibility branch that
 * duplicates it, or the two could disagree.
 *
 * Order within each list is the server's, unchanged.
 */
export function splitKbsByOwnership<K extends Pick<KnowledgeBase, 'myRole'>>(
  kbs: readonly K[],
): { ownedKbs: K[]; sharedKbs: K[] } {
  const ownedKbs: K[] = [];
  const sharedKbs: K[] = [];
  for (const kb of kbs) {
    (kb.myRole === 'owner' ? ownedKbs : sharedKbs).push(kb);
  }
  return { ownedKbs, sharedKbs };
}

type KbRoleShape = Pick<KnowledgeBase, 'effectiveRole' | 'roleOrigin' | 'myRole' | 'previewRole' | 'isGlobal' | 'visibility' | 'isPublished'>;

/**
 * The role the caller holds on `kb` („Deine Berechtigung"): the previewed
 * role in a preview, else their kb_members row, else the implicit role the
 * server resolved (a published public topic's viewer, a system admin's admin
 * on a public topic), else an implicit viewer.
 *
 * A superadmin's elevation is not a role they hold: the server resolves a
 * superadmin to owner on every topic (roleOrigin 'superadmin'), which would
 * label every topic „Besitzer". For them this is their kb_members row, else
 * the viewer role of a published public topic, else null — they hold none and
 * act on the system role alone. Their access stays elevated: rights,
 * settings and the preview read kbEffectiveRole or the system role.
 */
export function kbHeldRole(kb: KbRoleShape): KbRole | null {
  if (kb.previewRole) return kb.previewRole;
  if (kb.roleOrigin === 'superadmin') {
    if (kb.myRole) return kb.myRole;
    return (kb.isGlobal || kb.visibility === 'public') && kb.isPublished ? 'view' : null;
  }
  return kbEffectiveRole(kb);
}

/** Whether the superadmin elevation lifts the caller above the role they hold. */
export function kbSuperadminElevated(kb: KbRoleShape): boolean {
  return !kb.previewRole && kb.roleOrigin === 'superadmin' && kbHeldRole(kb) !== 'owner';
}

/**
 * The role the caller acts with on `kb`: the previewed role in a preview,
 * else the server's resolution (effectiveRole, implicit roles and the
 * superadmin elevation included), else the raw kb_members row, else an
 * implicit viewer.
 */
export function kbEffectiveRole(kb: Pick<KnowledgeBase, 'effectiveRole' | 'myRole' | 'previewRole'>): KbRole {
  return kb.previewRole ?? kb.effectiveRole ?? kb.myRole ?? 'view';
}

/**
 * Whether the caller's chats on `kb` are read-only for now: they joined the
 * public topic themselves and it is not published (server field
 * chatReadOnly, kbaccess.StagedReadOnly). Never in a preview.
 */
export function kbChatReadOnly(kb: Pick<KnowledgeBase, 'chatReadOnly' | 'previewRole'> | null): boolean {
  return !!kb && !kb.previewRole && kb.chatReadOnly === true;
}

/** The public topic was taken offline and released again after the chat's last message. */
export function topicReleasedSince(
  kb: Pick<KnowledgeBase, 'isPublished' | 'republishedAt'> | null | undefined, last: Pick<Message, 'createdAt'> | undefined,
): boolean {
  if (!kb?.republishedAt || !kb.isPublished || !last?.createdAt) return false;
  return Date.parse(last.createdAt) < Date.parse(kb.republishedAt);
}

/**
 * Whether chatting with `kb` takes a join first (kbaccess.RequiresJoin): a
 * published public topic the caller holds no kb_members row of (myRole null),
 * whatever their system role — system admins and superadmins join like
 * everyone else, although they read and manage the topic without joining.
 * A staged topic cannot be joined and never requires it. Never in a preview.
 */
export function kbRequiresJoin(kb: Pick<KnowledgeBase, 'myRole' | 'previewRole' | 'isGlobal' | 'visibility' | 'isPublished'> | null): boolean {
  if (!kb || kb.previewRole) return false;
  return (kb.visibility === 'public' || kb.isGlobal === true) && kb.isPublished !== false && !kb.myRole;
}
