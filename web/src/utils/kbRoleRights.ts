import type { KbRole, KbSourceFlag, KbSourceFlags, KnowledgeBase } from '../types';

/**
 * The "Berechtigungen" matrix of one KB: what each KB role may do in it.
 * Rendered rotated (decided 2026-10-16): rights are rows, grouped; roles are
 * columns.
 *
 * Most of it is FIXED: the role ladder is code, not data
 * (kbaccess.EffectiveRole in go-backend/internal/kbaccess/middleware.go), and
 * each right below names the routes whose gate it mirrors. Only the cells
 * bound to a per-KB source flag (migration 0089) are editable; their value is
 * the KB's own flag. Changing a fixed cell would need a configurable permission
 * model, which does not exist (decided 2026-10-16: show it, don't fake it).
 */
export type KbRight =
    | 'invite'          // invite people (/members, /invite-links — kbAdminChain today)
    | 'seeSources'      // the sidebar source list
    | 'addSources'      // upload / add sources: file, text, web, RSS, Confluence, Git
    | 'previewSources'  // the in-app preview (PDF, media, documents, spreadsheet tabs), no download
    | 'downloadSources' // download the original; includes the preview
    | 'editSources'     // change, sync, delete, reprocess sources (kbManageSourcesChain: role ≥ edit)
    | 'seeCitations';   // citations under answers

/** Row groups as rendered: the topic, the sidebar's sources, the answers. */
export const KB_RIGHT_GROUPS: readonly { id: 'topic' | 'sidebar' | 'answers'; rights: readonly KbRight[] }[] = [
    { id: 'topic', rights: ['invite'] },
    { id: 'sidebar', rights: ['seeSources', 'addSources', 'previewSources', 'downloadSources', 'editSources'] },
    { id: 'answers', rights: ['seeCitations'] },
];

export const KB_RIGHTS: readonly KbRight[] = KB_RIGHT_GROUPS.flatMap(g => g.rights);

/** Each right's row label (a translation key); also the KB settings search's keywords for Berechtigungen. */
export const RIGHT_LABEL_KEY: Record<KbRight, string> = {
    invite: 'rrRightInvite', seeSources: 'rrRightSeeSources', addSources: 'rrRightAddSources',
    previewSources: 'rrRightPreviewSources', downloadSources: 'rrRightDownloadSources', editSources: 'rrRightEditSources', seeCitations: 'rrRightSeeCitations',
};

/**
 * Columns left to right: strongest role first. The owner is no column: the UI
 * shows it as „Verwalten" (crown icon instead of the shield), and the matrix
 * holds no owner-only right.
 */
export type KbMatrixRole = Exclude<KbRole, 'owner'>;
export const KB_ROLE_COLUMNS: readonly KbMatrixRole[] = ['admin', 'edit', 'view'];

/** Roles whose rights are all fixed (shown muted, and not in the narrow layout). */
export const KB_ALWAYS_ALL_ROLES: readonly KbMatrixRole[] = ['admin'];

/** Roles a KB admin configures here (the narrow layout's role switcher). */
export const KB_CONFIGURABLE_ROLES: readonly KbMatrixRole[] = ['edit', 'view'];

/**
 * A cell is fixed by the ladder, bound to one of the KB's flags, or not
 * applicable to the role at all ("–": a viewer who could add or edit sources
 * would be an editor). `scope` is the translation key of the text a granted
 * cell shows instead of a check mark (which roles the right reaches, e.g.
 * "bis Admin"). A fixed cell can still depend on a flag (`requires`): it is
 * granted only while that flag is on.
 */
export type KbRightCell =
    | { kind: 'fixed'; granted: boolean; scope?: string; requires?: KbSourceFlag }
    | { kind: 'flag'; flag: KbSourceFlag }
    | { kind: 'na' };

const yes = (scope?: string): KbRightCell => ({ kind: 'fixed', granted: true, scope });
const yesIf = (requires: KbSourceFlag): KbRightCell => ({ kind: 'fixed', granted: true, requires });
const no: KbRightCell = { kind: 'fixed', granted: false };
const na: KbRightCell = { kind: 'na' };
const flag = (f: KbSourceFlag): KbRightCell => ({ kind: 'flag', flag: f });

/*
 * The table. Owner and KB admin always have every capability (API.md "Source
 * permissions": always granted, whatever the flags say); the owner can hand out
 * every assignable role, and so can an admin (kbaccess.Assignable: view, edit,
 * admin — the owner moves only through the transfer endpoint). Inviting is admin-only
 * until the invite-rights card lands (then a select: Nein / als Leser / bis
 * Bearbeiter); editors and viewers show today's "Nein".
 *
 * The rights form a pyramid (decided 2026-10-16): "see" (the sidebar list)
 * and citations are independent; adding, downloading and editing sources all
 * act on the list and so need "see" of the same role — editing too, although
 * it is fixed by role (see FLAG_REQUIRES and the `requires` of the editor's
 * editSources cell). Viewers can never add or edit sources: that would make
 * them editors. Selecting sources for an answer is not a permission: whoever
 * sees the list may select from it.
 */
const MATRIX: Record<KbRole, Record<KbRight, KbRightCell>> = {
    owner: {
        invite: yes('rrScopeAllRoles'),
        seeSources: yes(), addSources: yes(), previewSources: yes(), downloadSources: yes(), editSources: yes(), seeCitations: yes(),
    },
    admin: {
        invite: yes('rrScopeAllRoles'),
        seeSources: yes(), addSources: yes(), previewSources: yes(), downloadSources: yes(), editSources: yes(), seeCitations: yes(),
    },
    edit: {
        invite: no,
        seeSources: flag('editorSeeSources'), addSources: flag('editorAddSources'),
        previewSources: flag('editorPreviewSources'),
        downloadSources: flag('editorDownloadSources'), editSources: yesIf('editorSeeSources'),
        seeCitations: flag('editorSeeCitations'),
    },
    view: {
        invite: no,
        seeSources: flag('viewerSeeSources'), addSources: na,
        previewSources: flag('viewerPreviewSources'),
        downloadSources: flag('viewerDownloadSources'), editSources: na,
        seeCitations: flag('viewerSeeCitations'),
    },
};

export function kbRightCell(role: KbRole, right: KbRight): KbRightCell {
    return MATRIX[role][right];
}

/**
 * Flags that only mean something while another one is on: a role can only add
 * to (editors only) or download from the sidebar list it can see. Shown
 * disabled (with a hint) while the prerequisite is off. Citations have no
 * prerequisite.
 */
export const FLAG_REQUIRES: Partial<Record<KbSourceFlag, KbSourceFlag>> = {
    viewerPreviewSources: 'viewerSeeSources',
    viewerDownloadSources: 'viewerSeeSources',
    editorAddSources: 'editorSeeSources',
    editorPreviewSources: 'editorSeeSources',
    editorDownloadSources: 'editorSeeSources',
};

/**
 * Flags another flag already grants: the download includes the preview
 * (kbaccess.CapabilitiesFor: previewSources = see AND (preview OR download)).
 * While the granting flag is on, the cell shows checked and cannot be turned
 * off on its own.
 */
export const FLAG_IMPLIED_BY: Partial<Record<KbSourceFlag, KbSourceFlag>> = {
    viewerPreviewSources: 'viewerDownloadSources',
    editorPreviewSources: 'editorDownloadSources',
};

/**
 * The configurable roles that may open the preview without downloading
 * (see AND preview AND NOT download). The rights tab warns while any does:
 * the preview hands the file to the browser, so it is no protection for
 * confidential material.
 */
export function previewOnlyRoles(flags: KbSourceFlags): KbMatrixRole[] {
    const out: KbMatrixRole[] = [];
    if (flags.editorSeeSources && flags.editorPreviewSources && !flags.editorDownloadSources) out.push('edit');
    if (flags.viewerSeeSources && flags.viewerPreviewSources && !flags.viewerDownloadSources) out.push('view');
    return out;
}

/** The prerequisite flag of a cell (flag or fixed), if any. */
export function cellRequires(cell: KbRightCell): KbSourceFlag | undefined {
    if (cell.kind === 'flag') return FLAG_REQUIRES[cell.flag];
    return cell.kind === 'fixed' ? cell.requires : undefined;
}

/**
 * A cell resolved against the drafted flags: what it shows right now.
 * `blocked` = its prerequisite ("Sehen" of the same role) is off; a blocked
 * cell is shown as not granted and cannot be changed. `implied` = another
 * flag of the same role already grants it (the download includes the
 * preview); an implied cell is shown as granted and cannot be changed.
 */
export type KbRightState =
    | { kind: 'fixed'; granted: boolean; scope?: string; blocked: boolean }
    | { kind: 'flag'; flag: KbSourceFlag; checked: boolean; blocked: boolean; implied: boolean }
    | { kind: 'na' };

export function resolveRightCell(role: KbRole, right: KbRight, flags: KbSourceFlags): KbRightState {
    const cell = kbRightCell(role, right);
    if (cell.kind === 'na') return cell;
    const requires = cellRequires(cell);
    const blocked = requires != null && !flags[requires];
    if (cell.kind === 'flag') {
        const by = FLAG_IMPLIED_BY[cell.flag];
        const implied = !blocked && by != null && flags[by];
        return { kind: 'flag', flag: cell.flag, checked: (flags[cell.flag] || implied) && !blocked, blocked, implied };
    }
    return { kind: 'fixed', granted: cell.granted && !blocked, scope: cell.scope, blocked };
}

/** Defaults of migrations 0089 and 0107, used when a KB row predates the fields. */
export const SOURCE_FLAG_DEFAULTS: KbSourceFlags = {
    viewerSeeSources: false,
    viewerPreviewSources: false,
    viewerDownloadSources: false,
    viewerSeeCitations: false,
    editorSeeSources: true,
    editorAddSources: true,
    editorPreviewSources: true,
    editorDownloadSources: true,
    editorSeeCitations: true,
};

export const SOURCE_FLAGS = Object.keys(SOURCE_FLAG_DEFAULTS) as readonly KbSourceFlag[];

/** The KB's current flags, falling back to the migration defaults. */
export function sourceFlagsOf(kb: Partial<Pick<KnowledgeBase, KbSourceFlag>> | null | undefined): KbSourceFlags {
    const out = { ...SOURCE_FLAG_DEFAULTS };
    if (kb) for (const f of SOURCE_FLAGS) if (typeof kb[f] === 'boolean') out[f] = kb[f] as boolean;
    return out;
}

/** The PATCH body for what changed between `saved` and `draft`; null when nothing did. */
export function sourceFlagsPatch(saved: KbSourceFlags, draft: KbSourceFlags): Partial<KbSourceFlags> | null {
    const patch: Partial<KbSourceFlags> = {};
    for (const f of SOURCE_FLAGS) if (saved[f] !== draft[f]) patch[f] = draft[f];
    return Object.keys(patch).length ? patch : null;
}
