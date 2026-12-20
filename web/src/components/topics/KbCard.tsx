import { TopicFavoriteButton } from './TopicFavoriteButton';
import {
  Trash2, UserPlus, Globe, Pencil, FileText, Loader2, Users, Lock, Settings, Clock, RefreshCw,
} from 'lucide-react';
import {
  ActionMenu, Badge, Card, cardNeutralAccent, CardBand, CardContent, CardFooter, CardHairline, CardMetaItem, CardMetaLabel,
  CardMetaList, CardMetaValue, CardTitle, ScrollingText,
  SortableItemHandle, Tooltip, TooltipContent, TooltipTrigger, type ActionMenuItem,
} from '@ki4jlu/design-system';
import { visibilityState } from '../../utils/kbVisibility';
import type { KnowledgeBase } from '../../types';
import type { Language } from '../../i18n/translations';
import { formatRelativeCoarse } from '../../utils/dates';
import { CategoryPill } from './CategoryPill';
import { categoryDotColor } from '../kbSettings/assistant/startPageModel';
import { canOpenKbTopicSettings, canRenameKb, kbHeldRole } from '../../utils/kbAccess';
import { KB_ROLE_ICON, SUPERADMIN_ICON, kbHeldRoleLabel } from './kbRoleDisplay';
import { useFittingLineClamp } from '../../hooks/useFittingLineClamp';
import './HomeView.css';

/* ---------------------------------------------------------------------------
 * The KB tile, and the grid cells around it (card KI-783).
 *
 * WHY THIS FILE EXISTS. Every line below was module-private inside
 * `HomeView.tsx` until „Geteilte Knowledge Bases" became a top-level view of
 * its own. That view lists the same rows `HomeView`'s „Mit mir geteilt" section
 * lists, so it needs the same tile — and the card that commissioned it named
 * the alternative as the cost to avoid: "duplicated section-rendering logic".
 * So the renderer moved OUT rather than being copied: one definition,
 * `HomeView` and `SharedKbsView` as two mount points. Nothing here changed in
 * the move; it is a file boundary, not a rewrite.
 *
 * WHY THE STYLESHEET IS STILL `HomeView.css` AND THE CLASSES ARE STILL
 * `home-view__*`. Renaming the BEM block would be ~40 selector edits plus the
 * locators in two suites, for no behaviour — and the build's cascade guard
 * (`scripts/check-css-cascade.mjs`) reasons over the emitted stylesheets, so
 * adding an eighth source file here would be a change to the thing being
 * guarded for cosmetic reasons. The stylesheet is shared exactly as the
 * component is.
 * ------------------------------------------------------------------------- */

/** Translate function shape, as `useTheme()` publishes it. */
type T = (k: string) => string;

// Drei angezeigte Zustaende aus zwei gespeicherten. memberCount enthaelt den
// Owner, deshalb <= 1 und nicht === 0. Single source of truth for the
// three-way branch — text, CSS class and icon all derive from this instead
// of each re-implementing their own kb.visibility === 'public' check.
// Der Zaehler steht ausserhalb der Uebersetzung, weil t() keine
// Interpolation kann.
function visibilityBadge(kb: KnowledgeBase, t: T): string {
  const state = visibilityState(kb);
  if (state === 'public') return t('visibilityPublic');
  if (state === 'shared') return `${t('visibilityShared')} (${kb.memberCount})`;
  return t('visibilityPersonal');
}

// VisibilityBadge renders the three-state badge on every KB card, personal and
// public alike. It has to be shared: GET /api/kb hard-filters
// `WHERE kb.visibility = 'private'`, so a public KB never reaches the personal
// grid — and while the public grid rendered its own static "Global" chip, the
// 'public' state of this badge was unreachable code and the spec's third state
// shipped to nobody. One component, one branch, three reachable states.
const VISIBILITY_TONE = { public: 'success', shared: 'primary', personal: 'neutral' } as const;

// The icon says who can get in: everyone (globe), several people (people),
// only you (a lock).
const VISIBILITY_ICON = { public: Globe, shared: Users, personal: Lock } as const;

function VisibilityBadge({ kb, t, sharedBy }: { kb: KnowledgeBase; t: T; sharedBy?: string }) {
  const state = visibilityState(kb);
  const Icon = VISIBILITY_ICON[state];
  // On a card of a topic somebody else shared: „Geteilt von {name}" in place
  // of the member count, so the owner takes no meta line of its own. A long
  // name is cut with an ellipsis; the full text is the tooltip.
  const label = sharedBy ? t('visibilitySharedBy').replace('{name}', sharedBy) : visibilityBadge(kb, t);
  return (
    // In the card footer the chip group keeps its size; a „Geteilt von" badge
    // takes the rest of the row and cuts the name (`min-w-0`), the other
    // badges keep theirs (`shrink-0`). The
    // legacy badge rule sets no `flex-shrink`, so the utility is not shadowed.
    <Badge
      tone={VISIBILITY_TONE[state]}
      className={`home-view__badge ml-auto ${sharedBy ? 'min-w-0' : 'shrink-0'}`}
      title={sharedBy ? label : undefined}
      data-testid="kb-visibility-badge"
    >
      <Icon size={10} aria-hidden="true" className="shrink-0" />
      {sharedBy ? <span className="min-w-0 truncate">{label}</span> : label}
    </Badge>
  );
}

/**
 * „Genutzt": the caller's OWN last use (`myLastActivityAt`), „noch nie" when
 * they never used the topic. Not `lastActivityAt` — that is everyone's, and on
 * a shared topic it told a reader nothing about their own use.
 */
function kbUsedValue(kb: KnowledgeBase, language: Language, t: T): string {
  return kb.myLastActivityAt ? formatRelativeCoarse(kb.myLastActivityAt, language) : t('kbCardNeverUsed');
}

/** Who shared a topic the caller does not own, or nothing (own and public topics). */
function kbSharedBy(kb: KnowledgeBase, currentUserId: string | undefined, t: T): string | undefined {
  // A global topic has no owner — „Öffentlich" on the badge says whose it is.
  if (kb.userId === currentUserId || visibilityState(kb) !== 'shared') return undefined;
  const fullName = `${kb.ownerFirstName || ''} ${kb.ownerLastName || ''}`.trim();
  return fullName || kb.ownerUsername || t('unknownUser');
}

// A scent chip shows icon + count only; the full phrase ("36 Dateien") is the
// tooltip and the screen-reader text.
function CountChip({ icon, n, label }: { icon: React.ReactNode; n: number; label: string }) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Badge className="home-view__chip">
          {icon}
          <span aria-hidden="true">{n}</span>
          <span className="sr-only">{label}</span>
        </Badge>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}

// KbCardChips is the compact metadata slice on each KB card (improvement #6):
// the file scent chip. Files being ingested are a meta line („Wird
// aktualisiert"), not a chip: the footer hides while the card is hovered, so a
// chip's tooltip could not be reached, and its text did not fit beside a
// badge at the narrowest track. Lucide icons (#2), status tokens (#1).
//
// NO FRESHNESS CHIP ANY MORE (developer mockup). Its information moved: in
// the card it is the „Aktualisiert" meta line (`lastIngestedAt`, when content
// was last successfully ingested — the chip showed the OLDEST file's date); in
// the list row it is dropped, see the row below for why.
// NO MESSAGE CHIP: `turnCount` counts every user's turns on every
// surface, and readers took it for their own chats; the topic's usage is in
// the KB settings section Feedback.
/**
 * The card footer's chip group: `shrink-0`, one row, never wrapping — a
 * „Geteilt von" badge beside it gives way instead and cuts the owner's name
 * (see VisibilityBadge). It fits at the 280px track because every chip is an
 * icon and a number (the `FooterInsideCardAtNarrowestTrack` and
 * `LongOwnerNameKeepsChipsOnOneRow` stories). The list row shows its counts
 * in columns instead.
 */
function KbCardChips({ kb, t }: { kb: KnowledgeBase; t: T }) {
  const files = kb.fileCount ?? 0;
  if (files === 0) return null;
  return (
    <div className="flex shrink-0 items-center gap-stack-sm">
      {files > 0 && (
        <CountChip icon={<FileText size={12} aria-hidden="true" />} n={files} label={t('kbFilesChip').replace('{n}', String(files))} />
      )}
    </div>
  );
}

/**
 * One line of the card's meta block: the design system's `CardMetaItem` — a
 * 16px icon, a muted label and a bold value, „Genutzt **gestern**". The value
 * is one line cut with an ellipsis, so every card's meta block has the same
 * height per line count and the equal-height grid only absorbs the number of
 * lines.
 */
function MetaLine({ icon, label, value, testId, tone }: { icon: React.ReactNode; label: string; value: React.ReactNode; testId: string; tone?: 'neutral' | 'primary' }) {
  return (
    <CardMetaItem data-testid={testId} tone={tone}>
      {icon}
      <CardMetaLabel>{label}</CardMetaLabel>
      <CardMetaValue>{value}</CardMetaValue>
    </CardMetaItem>
  );
}

/* `PublicKbCard` and `PublicKbCardProps` stood here and are deleted
   (18.09.2026). It was the tile of the „Favoriten" section, then of „Global
   sichtbar" on „Geteiltes Wissen"; both are gone, and global topics are drawn
   by the catalog's own card in „Entdecken" now. Its two admin actions are not
   lost — editing a global topic is `AdminGlobalKbsTab`, deleting one is the
   admin KB overview. */


/**
 * The list view's columns: name (elastic), sources, last activity,
 * sharing, star + menu. Shared by the rows and `KbListHeader`, so the labels
 * stand over their values. Below `md` the count and date columns drop out.
 */
const KB_ROW_COLUMNS =
  'grid grid-cols-[minmax(0,1fr)_auto_auto] gap-x-4 md:grid-cols-[minmax(0,1fr)_4.5rem_8rem_7.5rem_auto] [&>*:nth-child(2)]:max-md:hidden [&>*:nth-child(3)]:max-md:hidden';

/**
 * The same columns with the caller's Berechtigung after the name („Geteiltes
 * Wissen", mockup KI-1089). The role stays on narrow screens; the counts and
 * the date drop out as above.
 */
const KB_ROW_COLUMNS_WITH_ROLE =
  'grid grid-cols-[minmax(0,1fr)_auto_auto_auto] gap-x-4 md:grid-cols-[minmax(0,1fr)_8.5rem_4.5rem_8rem_7.5rem_auto] [&>*:nth-child(3)]:max-md:hidden [&>*:nth-child(4)]:max-md:hidden';

/** The caller's Berechtigung on a topic as a card's meta line: „Du bist Admin". */
function KbRoleMetaLine({ kb, t }: { kb: KnowledgeBase; t: T }) {
  const role = kbHeldRole(kb);
  const Icon = role ? KB_ROLE_ICON[role] : SUPERADMIN_ICON;
  return (
    <MetaLine
      testId="kb-meta-role"
      icon={<Icon aria-hidden="true" />}
      label={t('kbCardRole')}
      value={<>{kbHeldRoleLabel(t, role)}{role === 'owner' && <span className="sr-only"> {t('kbRoleOwnerSr')}</span>}</>}
      tone="primary"
    />
  );
}

/** The caller's Berechtigung on a topic, as a badge (list row). */
export function KbRoleBadge({ kb, t }: { kb: KnowledgeBase; t: T }) {
  const role = kbHeldRole(kb);
  const Icon = role ? KB_ROLE_ICON[role] : SUPERADMIN_ICON;
  return (
    <Badge tone={role === 'view' ? 'neutral' : 'primary'} className="shrink-0">
      <Icon size={10} aria-hidden="true" />
      {kbHeldRoleLabel(t, role)}
      {role === 'owner' && <span className="sr-only">{t('kbRoleOwnerSr')}</span>}
    </Badge>
  );
}

/** The column labels over the list view's rows. */
export function KbListHeader({ t, showRole = false }: { t: T; showRole?: boolean }) {
  return (
    <div aria-hidden="true" className={`${showRole ? KB_ROW_COLUMNS_WITH_ROLE : KB_ROW_COLUMNS} border-l-4 border-transparent pl-6 pr-3 text-xs font-medium text-on-surface-variant`}>
      <span>{t('kbListColTopic')}</span>
      {showRole && <span className="text-right md:text-left">{t('kbListColAccess')}</span>}
      <span className="text-right">{t('kbListColSources')}</span>
      <span className="text-right">{t('kbListColLastUsed')}</span>
      <span className="text-right">{t('kbListColSharing')}</span>
      <span className="w-14" />
    </div>
  );
}

export interface PrivateKbCardProps {
  kb: KnowledgeBase;
  currentUserId?: string;
  /**
   * The caller's SYSTEM role: renaming and the topic settings resolve a
   * superadmin to owner, which the card cannot decide from `kb` alone.
   */
  systemRole?: string;
  removingKb: boolean;
  t: T;
  language: Language;
  onSelectKB: (kb: KnowledgeBase) => void;
  /** „Teilen": opens the topic with Thema-Einstellungen on Mitglieder. */
  onOpenShare: (kb: KnowledgeBase, e: React.MouseEvent) => void;
  onToggleFavorite: (kb: KnowledgeBase, e: React.MouseEvent) => void;
  /** One compact line instead of a card — the list view. */
  compact?: boolean;
  /** Shows the caller's Berechtigung (badge on the card, column in the row) — „Geteiltes Wissen". */
  showRole?: boolean;
  /** „Einstellungen": opens the topic with Thema-Einstellungen on Startseite. */
  onOpenSettings: (kb: KnowledgeBase, e: React.MouseEvent) => void;
  onRenameKB: (kb: KnowledgeBase, e: React.MouseEvent) => void;
  onDeleteKB: (kb: KnowledgeBase, e: React.MouseEvent) => void;
}

/**
 * The per-topic actions for the ⋯ menu — ONE list for the card and the list
 * row (and the same entries in the same order wherever a topic has a menu).
 * Only actions on the topic itself (developer guideline, 2026-10-29):
 *   Umbenennen… / Teilen… · Einstellungen ↗ · Löschen…
 * „…" opens a dialog and keeps the overview, ↗ lands in the topic. Teilen…
 * and Einstellungen jump straight to their section of the topic's settings
 * (Mitglieder, Startseite) rather than rebuilding them here. An entry the
 * caller may not use is not shown — no badges; the RAG configuration is a
 * row action of the admin console's KB-Übersicht. The favorite is the star on the card / row.
 * Every gate is the shared predicate the rest of the app uses. The handlers
 * only call `stopPropagation`, which a menu's DOM `Event` shares with a
 * `React.MouseEvent`.
 */
function kbCardActions({
  kb, currentUserId, systemRole, removingKb, t, onOpenShare, onOpenSettings, onRenameKB, onDeleteKB,
}: Pick<PrivateKbCardProps,
  'kb' | 'currentUserId' | 'systemRole' | 'removingKb' | 't' | 'onOpenShare' | 'onOpenSettings' | 'onRenameKB' | 'onDeleteKB'>,
): ActionMenuItem[] {
  const asMouse = (e: Event) => e as unknown as React.MouseEvent;
  const items: ActionMenuItem[] = [];
  // Rename: owner-only (superadmin resolves to owner), mirroring
  // kbaccess.CanRename on the server — a KB admin edits everything but the name.
  if (canRenameKb(kb, systemRole)) {
    items.push({ label: `${t('rename')}…`, icon: <Pencil size={16} aria-hidden="true" />, onSelect: e => onRenameKB(kb, asMouse(e)) });
  }
  // Teilen and Einstellungen open the topic's settings, so they are offered
  // exactly where that window is: the same predicate as the topic view's gear.
  const canSettings = canOpenKbTopicSettings(kb, systemRole, currentUserId);
  if (canSettings) {
    items.push({ label: `${t('share')}…`, icon: <UserPlus size={16} aria-hidden="true" />, onSelect: e => onOpenShare(kb, asMouse(e)) });
    items.push({
      label: t('settings'),
      icon: <Settings size={16} aria-hidden="true" />,
      opensPage: true,
      separatorBefore: true,
      onSelect: e => onOpenSettings(kb, asMouse(e)),
    });
  }
  // Deleting and leaving both need a kb_members row: a system admin who sees
  // a topic without one (a staged public topic) has nothing to leave.
  if (!kb.myRole) return items;
  const removeLabel = (kb.isGlobal || kb.visibility === 'public' || kb.myRole !== 'owner')
    ? t('leaveTopic') : t('delete');
  items.push({
    label: `${removeLabel}…`,
    icon: <Trash2 size={16} aria-hidden="true" />,
    destructive: true,
    disabled: removingKb,
    separatorBefore: true,
    onSelect: e => onDeleteKB(kb, asMouse(e)),
  });
  return items;
}

/* THE HOVER SWAP. Out first, then in: what leaves fades fast (150ms) and what
   arrives follows after 100ms over 300ms, so the two texts never sit on top of
   each other half-transparent. Each side carries its own delay for both
   directions — a transition takes its timing from the state it moves TO. Only
   the opacity changes: the description stays where it is, nothing slides. */
const AT_REST_FADE =
  'transition-opacity duration-300 delay-100 ease-out group-focus-within/kb-card:opacity-0 group-focus-within/kb-card:duration-150 group-focus-within/kb-card:delay-0 group-hover/kb-card:opacity-0 group-hover/kb-card:duration-150 group-hover/kb-card:delay-0';

const DESCRIPTION_FADE =
  'opacity-0 transition-opacity duration-150 ease-out group-focus-within/kb-card:opacity-100 group-focus-within/kb-card:duration-300 group-focus-within/kb-card:delay-100 group-hover/kb-card:opacity-100 group-hover/kb-card:duration-300 group-hover/kb-card:delay-100';

/**
 * The card's description, over the meta block and the footer (`inset-x-5`
 * and `bottom-4` are the footer's own padding). The OUTER box is set by the
 * card and measured; the text inside keeps its own height and clamps to the
 * whole lines that fit the box. The clamp has to sit on a box as tall as its
 * text: `line-clamp` only places the ellipsis, and in a taller box the lines
 * after it still render, so the next one would show up cut.
 */
function CardDescription({ text }: { text: string }) {
  const [ref, lines] = useFittingLineClamp<HTMLDivElement>();
  return (
    <div
      ref={ref}
      className={`pointer-events-none absolute inset-x-5 top-0 bottom-4 min-w-0 overflow-hidden text-sm text-on-surface-variant ${DESCRIPTION_FADE} group-focus-within/kb-card:pointer-events-auto group-hover/kb-card:pointer-events-auto`}
    >
      <p
        className="m-0 line-clamp-4"
        style={lines ? { WebkitLineClamp: lines } : undefined}
        data-testid="kb-card-description"
      >
        {text}
      </p>
    </div>
  );
}

/** A click on one of the card's own controls — or on its portaled menu, whose
 *  React events still bubble through the card. */
const isControlClick = (e: React.MouseEvent) =>
  (e.target as HTMLElement).closest('button, a, [role="menu"], [role="menuitem"]') !== null;

// PrivateKbCard is one tile in „Mein Wissen" and in „Geteiltes Wissen" — the
// same card in both, since the only difference between them is the caller's own
// role, which the card already reads off myRole.
export function PrivateKbCard({
  kb, currentUserId, systemRole, removingKb, t, language, onSelectKB, onOpenShare, onToggleFavorite, onOpenSettings, onRenameKB, onDeleteKB, compact = false, showRole = false,
}: PrivateKbCardProps) {
  const menu = (
    <ActionMenu
      actions={kbCardActions({ kb, currentUserId, systemRole, removingKb, t, onOpenShare, onOpenSettings, onRenameKB, onDeleteKB })}
      label={`${t('kbActions')}: ${kb.name}`}
      triggerClassName={compact ? 'size-6 rounded-[var(--ui-radius-control)]' : 'size-7 rounded-[var(--ui-radius-control)]'}
    />
  );

  const favoriteButton = (className: string) => (
    <TopicFavoriteButton
      t={t}
      favorite={kb.isFavorite}
      className={className}
      onClick={e => onToggleFavorite(kb, e)}
    />
  );

  const nameButton = (
    // One line in the card's band and in the list row. A name that does not
    // fit is cut with an ellipsis and scrolls to its end while the pointer
    // rests on the card (or the button holds the focus).
    <ScrollingText asChild>
      <button
        type="button"
        className="text-button home-view__kb-name-btn"
        aria-label={`${t('openKb')}: ${kb.name}`}
        onClick={(e) => { e.stopPropagation(); onSelectKB(kb); }}
      >
        {kb.name}
      </button>
    </ScrollingText>
  );

  /* THE LIST ROW (developer mockup „Hairline", Liste, 30.10.2026): a DS Card
     with the category's colour as its left edge and a faint tint from it
     (grey edge, no tint without a category); the name with the category pill
     under it, then one column each for sources, last activity and
     sharing, then the star and the ⋯ menu. The columns are `KB_ROW_COLUMNS`,
     which `KbListHeader` labels. */
  if (compact) {
    const files = kb.fileCount ?? 0;
    const processing = kb.processingFileCount ?? 0;
    return (
      <Card
        accent
        tint={!!kb.category}
        accentColor={kb.category ? categoryDotColor(kb.category) : cardNeutralAccent}
        interactive
        role="presentation"
        onClick={(e) => { if (!isControlClick(e)) onSelectKB(kb); }}
        className={`${showRole ? KB_ROW_COLUMNS_WITH_ROLE : KB_ROW_COLUMNS} group/kb-row relative cursor-pointer items-center py-3 pl-6 pr-3`}
      >
        <div className="flex min-w-0 flex-col items-start gap-1">
          <span className="max-w-full truncate font-semibold text-on-surface">{nameButton}</span>
          {kb.category && <CategoryPill category={kb.category} small />}
        </div>
        {showRole && <div className="flex justify-end md:justify-start"><KbRoleBadge kb={kb} t={t} /></div>}
        <div className="flex justify-end gap-1">
          {processing > 0
            ? (
              <Badge tone="primary" className="home-view__chip">
                <Loader2 size={12} className="animate-spin" aria-hidden="true" />
                {t('kbProcessingChip').replace('{n}', String(processing))}
              </Badge>
            )
            : <CountChip icon={<FileText size={12} aria-hidden="true" />} n={files} label={t('kbFilesChip').replace('{n}', String(files))} />}
        </div>
        <span className="truncate text-right text-sm text-on-surface-variant">
          {kbUsedValue(kb, language, t)}
        </span>
        <div className="flex justify-end"><VisibilityBadge kb={kb} t={t} /></div>
        <div className="flex items-center justify-end">
          {favoriteButton('size-7 shrink-0 rounded-[var(--ui-radius-control)] text-on-surface-variant')}
          {menu}
        </div>
        {/* The drag grip, in the row's left padding beside the name. Last
            child, so the columns' `nth-child` rules still count the same;
            positioned, so it takes no grid cell. Shown on hover and to the
            keyboard, as on the card. Without hover (touch) it is invisible,
            so it lets taps through to the row: a long press on the row drags. */}
        <SortableItemHandle
          vertical
          label={`${t('kbMoveCard')}: ${kb.name}`}
          className="absolute top-1/2 left-1 z-10 h-8 w-4 -translate-y-1/2 cursor-grab rounded-[var(--ui-radius-control)] text-on-surface-variant opacity-0 transition-opacity focus-visible:opacity-100 group-hover/kb-row:opacity-100 [@media(hover:none)]:pointer-events-none"
        />
      </Card>
    );
  }

  return (
    // Card-level click is a mouse convenience (role="presentation"); the
    // accessible control is the KB-name button below, which carries the
    // label and the keyboard path.
    <Card
      interactive
      accentColor={kb.category ? categoryDotColor(kb.category) : undefined}
      className="group/kb-card relative h-full cursor-pointer"
      data-testid="kb-card"
      role="presentation"
      onClick={(e) => { if (!isControlClick(e)) onSelectKB(kb); }}
    >
      {/* THE HAIRLINE CARD (developer mockup „Hairline", 30.10.2026; glow
          05.11.2026): title, favorite star and ⋯ on the card's own surface,
          lit by a soft glow of the category's colour rising from a rule in
          that colour with the category on it. Without a category: a faint
          glow in the primary colour over a 1px rule in the border colour. */}
      {/* The drag grip: top centre, over the band's top padding, so it takes
          no room from the title. Only inside a sortable grid; shown on hover
          and to the keyboard. Without hover it lets taps through to the card,
          where a long press drags. */}
      <SortableItemHandle
        label={`${t('kbMoveCard')}: ${kb.name}`}
        className="absolute top-0.5 left-1/2 z-10 h-5 w-9 -translate-x-1/2 cursor-grab rounded-[var(--ui-radius-control)] text-on-surface-variant opacity-0 transition-opacity focus-visible:opacity-100 group-hover/kb-card:opacity-100 [@media(hover:none)]:pointer-events-none"
      />
      <CardBand data-testid="kb-card-band">
        <CardTitle>{nameButton}</CardTitle>
        {/* „Make favorite" (the empty star) shows on hover and to the keyboard
            only; a favorite keeps its filled star. Without hover (touch) it
            stays visible, since nothing would ever reveal it. */}
        {favoriteButton(
          `size-7 shrink-0 rounded-[var(--ui-radius-control)] text-on-surface-variant${kb.isFavorite ? '' : ' opacity-0 transition-opacity focus-visible:opacity-100 group-hover/kb-card:opacity-100 [@media(hover:none)]:opacity-100'}`,
        )}
        {menu}
      </CardBand>
      <CardHairline>{kb.category && <CategoryPill category={kb.category} onHairline />}</CardHairline>

      {/* At rest, the activity — the meta block and the footer; hovered (or
          holding the focus) the card says what the topic is instead: its
          description, as on its title card. The description lies over both and
          they fade out, so it adds no height. It spans the meta block AND the
          footer (the wrapper holds both), and clamps to the lines that fit
          there, so it never ends in a half-cut line. */}
      <div className="relative flex min-h-0 flex-1 flex-col">
        <CardDescription text={kb.description?.trim() || t('kbHeaderDefault')} />
        <CardContent className={`flex flex-col pb-0 ${AT_REST_FADE}`}>
          {/* Three lines at most (role, Genutzt, Aktualisiert), reserved on
              every card, so cards of every view have the same size. */}
          <CardMetaList className="mb-3 min-h-14">
            {/* The meta block (KI-848, developer mockup): „Genutzt" (last use),
                „Aktualisiert" (`lastIngestedAt`, the last successful ingest —
                omitted while nothing has been ingested) and, for a topic somebody else owns, who shared it. Values
                are `formatRelativeCoarse`: „gestern", „vor 7 Tagen", „vor 3
                Stunden" (the unit rule is written down in utils/dates.ts). */}
            {/* On „Geteiltes Wissen": the caller's Berechtigung, as the first meta line. */}
            {showRole && <KbRoleMetaLine kb={kb} t={t} />}
            <MetaLine
              testId="kb-meta-used"
              icon={<Clock aria-hidden="true" />}
              label={t('kbCardUsed')}
              value={kbUsedValue(kb, language, t)}
            />
            {/* While files are being ingested, that replaces „Aktualisiert". */}
            {(kb.processingFileCount ?? 0) > 0 ? (
              <MetaLine
                testId="kb-meta-processing"
                tone="primary"
                icon={<Loader2 aria-hidden="true" className="motion-safe:animate-spin" />}
                label={t('kbCardUpdating')}
                value={t(kb.processingFileCount === 1 ? 'kbCardUpdatingOne' : 'kbCardUpdatingMany').replace('{n}', String(kb.processingFileCount))}
              />
            ) : kb.lastIngestedAt && (
              <MetaLine
                testId="kb-meta-updated"
                icon={<RefreshCw aria-hidden="true" />}
                label={t('kbCardUpdated')}
                value={formatRelativeCoarse(kb.lastIngestedAt, language)}
              />
            )}
          </CardMetaList>
        </CardContent>
        {/* Footer: scent chips left (one row, never wrapping), the
            visibility badge right — both inside the card at every width the
            grid renders (card KI-843). Hidden while the description shows. */}
        <CardFooter className={`justify-between ${AT_REST_FADE} group-focus-within/kb-card:pointer-events-none group-hover/kb-card:pointer-events-none`}>
          <KbCardChips kb={kb} t={t} />
          <VisibilityBadge kb={kb} t={t} sharedBy={kbSharedBy(kb, currentUserId, t)} />
        </CardFooter>
      </div>
    </Card>
  );
}
