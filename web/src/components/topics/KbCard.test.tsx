import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { KbListHeader, KbRoleBadge, PrivateKbCard } from './KbCard';
import { translations, type Language } from '../../i18n/translations';
import type { KnowledgeBase } from '../../types';

/* ---------------------------------------------------------------------------
 * The KB card's meta lines (card KI-848, developer mockup).
 *
 * ORACLES, independent of the code under test:
 *  - translations.ts for every label („Genutzt"/"Used", „Aktualisiert"/
 *    "Updated", „von {name}"/"by {name}"), looked up here;
 *  - the relative values written out BY HAND — CLDR's phrases as ICU renders
 *    them with `numeric: 'auto'` („gestern", „vor 7 Tagen") — against a FIXED
 *    clock (fake timers), so nothing depends on when the suite runs;
 *  - the DOM: which element holds the value (the bold part is its own element,
 *    separate from the label), and what the footer does and does not contain.
 * ------------------------------------------------------------------------- */

const NOW = new Date('2026-09-29T12:00:00Z');
const DAY = 86_400_000;
const ago = (ms: number) => new Date(NOW.getTime() - ms).toISOString();

const tFor = (lang: Language) => (k: string) => (translations as Record<string, Record<Language, string>>)[k]?.[lang] ?? k;

function kb(over: Partial<KnowledgeBase> = {}): KnowledgeBase {
  return {
    id: 'kb-1', name: 'FAQ Test', description: null, userId: 'user-1', createdAt: '2026-01-05T09:00:00Z',
    isPro: false, 
    visibility: 'private', memberCount: 1, myRole: 'owner',
    ...over,
  };
}

function renderCard(item: KnowledgeBase, lang: Language = 'de') {
  return render(
    <PrivateKbCard
      kb={item}
      currentUserId="user-1"
      systemRole="user"
      removingKb={false}
      t={tFor(lang)}
      language={lang}
      onSelectKB={vi.fn()}
      onOpenShare={vi.fn()}
      onToggleFavorite={vi.fn()}
      onOpenSettings={vi.fn()}
      onRenameKB={vi.fn()}
      onDeleteKB={vi.fn()}
    />,
  );
}

/** The mockup card: 36 files, 53 messages, used yesterday, updated 7 days ago, „Privat". */
const MOCKUP = kb({ fileCount: 36, turnCount: 53, myLastActivityAt: ago(DAY), lastIngestedAt: ago(7 * DAY), oldestFileAt: ago(400 * DAY) });

beforeEach(() => { vi.useFakeTimers({ now: NOW }); });
afterEach(() => { vi.useRealTimers(); });

describe('PrivateKbCard meta lines', () => {
  it.each([
    ['de', 'gestern', 'vor 7 Tagen'],
    ['en', 'yesterday', '7 days ago'],
  ] as const)('renders the mockup card in %s: used %s, updated %s', (lang, used, updated) => {
    renderCard(MOCKUP, lang);
    const t = tFor(lang);

    const usedLine = screen.getByTestId('kb-meta-used');
    expect(usedLine).toHaveTextContent(`${t('kbCardUsed')} ${used}`);
    // The value is its own (bold) element, not part of the label's text node.
    expect(within(usedLine).getByText(used).textContent).toBe(used);

    const updatedLine = screen.getByTestId('kb-meta-updated');
    expect(updatedLine).toHaveTextContent(`${t('kbCardUpdated')} ${updated}`);
    expect(within(updatedLine).getByText(updated).textContent).toBe(updated);

    // Own topic: no owner on the badge.
    expect(screen.getByTestId('kb-visibility-badge')).not.toHaveTextContent(translations.visibilitySharedBy.de.replace(' {name}', ''));
  });

  // ORACLE: „Genutzt" is the caller's own last use — everyone's
  // (lastActivityAt) and the topic's creation date are never shown in its place.
  it('shows „noch nie" for „Genutzt" when the caller never used the topic', () => {
    renderCard(kb({ createdAt: ago(3 * 3_600_000), lastActivityAt: ago(DAY) }));
    expect(screen.getByTestId('kb-meta-used')).toHaveTextContent('Genutzt noch nie');
  });

  it('reads the caller\'s own use, not everyone\'s', () => {
    renderCard(kb({ lastActivityAt: ago(3_600_000), myLastActivityAt: ago(7 * DAY) }));
    expect(screen.getByTestId('kb-meta-used')).toHaveTextContent('Genutzt vor 7 Tagen');
  });

  // ORACLE: translations.ts kbCardUpdating/kbCardUpdatingMany — files being
  // ingested are a visible meta line (the footer hides on hover, so a chip's
  // tooltip could not be read), in place of „Aktualisiert", and no footer chip.
  it('shows files being ingested as „Wird aktualisiert" in place of „Aktualisiert"', () => {
    const { container } = renderCard(kb({ fileCount: 40, processingFileCount: 3, lastIngestedAt: ago(DAY) }));
    expect(screen.getByTestId('kb-meta-processing')).toHaveTextContent('Wird aktualisiert 3 Dateien');
    expect(screen.queryByTestId('kb-meta-updated')).toBeNull();
    const footer = container.querySelector('[data-slot="card-footer"]') as HTMLElement;
    expect(footer.querySelectorAll('.home-view__chip')).toHaveLength(1);
  });

  it('omits the „Aktualisiert" line for a topic without files', () => {
    renderCard(kb({ myLastActivityAt: ago(DAY) }));
    expect(screen.getByTestId('kb-meta-used')).toBeInTheDocument();
    expect(screen.queryByTestId('kb-meta-updated')).toBeNull();
  });

  // ORACLE: translations.ts visibilitySharedBy — the owner of a topic somebody
  // else shared is named on the badge, not on a meta line of its own.
  it('names the owner of a topic somebody else shared on the badge', () => {
    renderCard(kb({ userId: 'user-9', myRole: 'view', ownerFirstName: 'Ada', ownerLastName: 'Lovelace', memberCount: 3 }));
    const label = translations.visibilitySharedBy.de.replace('{name}', 'Ada Lovelace');
    expect(screen.getByTestId('kb-visibility-badge')).toHaveTextContent(label);
    expect(screen.getByTestId('kb-visibility-badge')).toHaveAttribute('title', label);
    expect(screen.queryByText(/Lovelace/, { selector: '[data-slot="card-meta-value"]' })).toBeNull();
  });

  it('keeps the footer to the count chips and the badge — no freshness chip', () => {
    const { container } = renderCard(MOCKUP);
    const footer = container.querySelector('[data-slot="card-footer"]') as HTMLElement;
    const chips = Array.from(footer.querySelectorAll('.home-view__chip'));
    // One chip, the files (its sr-only phrase is the oracle). No message
    // count: `turnCount` (53 here) is every user's, so the card leaves it out.
    expect(chips.map((c) => c.querySelector('.sr-only')?.textContent)).toEqual([
      translations.kbFilesChip.de.replace('{n}', '36'),
    ]);
    expect(footer.textContent).not.toContain('53');
    expect(within(footer).getByText(translations.visibilityPersonal.de)).toBeInTheDocument();
    // The oldest date (400 days ago) is shown nowhere any more.
    expect(container.textContent).not.toMatch(/letztes Jahr|Ältester/);
  });
});

/* ---------------------------------------------------------------------------
 * „Teilen" in the card menu.
 *
 * It opens the topic's Thema-Einstellungen on Mitglieder, so it is offered to
 * exactly the callers who may open that window: the effective KB roles admin
 * and owner (its routes sit on kbAdminChain) — a superadmin resolves to owner
 * on every KB — plus the legacy owner column for a row that arrives without a
 * membership role.
 *
 * ORACLE: the server's role ladder (kbaccess.EffectiveRole in
 * go-backend/internal/kbaccess/middleware.go) applied to each fixture by hand,
 * and translations.ts for the item's name. The caller is 'user-1' throughout;
 * every fixture but the legacy one is owned by 'user-9', so the owner column
 * decides nothing there.
 * ------------------------------------------------------------------------- */
// ORACLE: translations.ts kbListColLastUsed — the list column holds the
// caller's own last use („noch nie" without one), so its header says „Zuletzt
// genutzt", not everyone's „Zuletzt aktiv".
describe('KbListHeader', () => {
  it('labels the last-use column as the caller\'s own use', () => {
    const { container } = render(<KbListHeader t={tFor('de')} />);
    const labels = Array.from(container.querySelectorAll('span')).map((s) => s.textContent);
    expect(labels).toEqual(['Thema', 'Quellen', 'Zuletzt genutzt', 'Freigabe', '']);
  });
});

describe('PrivateKbCard share item', () => {
  // Radix's dropdown measures and captures pointers, which jsdom lacks, and
  // its open path waits on real timers.
  beforeEach(() => {
    vi.useRealTimers();
    Element.prototype.hasPointerCapture = vi.fn(() => false);
    Element.prototype.setPointerCapture = vi.fn();
    Element.prototype.releasePointerCapture = vi.fn();
    Element.prototype.scrollIntoView = vi.fn();
  });

  async function shareItem(item: KnowledgeBase, systemRole: string, onOpenShare = vi.fn()) {
    const t = tFor('en');
    render(
      <PrivateKbCard
        kb={item}
        currentUserId="user-1"
        systemRole={systemRole}
        removingKb={false}
        t={t}
        language="en"
        onSelectKB={vi.fn()}
        onOpenShare={onOpenShare}
        onToggleFavorite={vi.fn()}
        onOpenSettings={vi.fn()}
        onRenameKB={vi.fn()}
        onDeleteKB={vi.fn()}
      />,
    );
    await userEvent.click(screen.getByRole('button', { name: new RegExp(`^${translations.kbActions.en}: `) }));
    // Every row here holds a membership or settings, so the menu opens.
    const menu = within(await screen.findByRole('menu'));
    return menu.queryByRole('menuitem', { name: `${translations.share.en}…` });
  }

  const othersKb = (over: Partial<KnowledgeBase>) => kb({ userId: 'user-9', ...over });

  it.each(['owner', 'admin'] as const)('offers it to a caller whose myRole is %s', async (myRole) => {
    expect(await shareItem(othersKb({ myRole }), 'user')).not.toBeNull();
  });

  it.each(['edit', 'view'] as const)('withholds it from a caller whose myRole is %s', async (myRole) => {
    expect(await shareItem(othersKb({ myRole }), 'user')).toBeNull();
  });

  it('offers it to a superadmin whose own KB role is only view', async () => {
    expect(await shareItem(othersKb({ myRole: 'view' }), 'superadmin')).not.toBeNull();
  });

  it('offers it on a row without myRole whose owner column is the caller', async () => {
    expect(await shareItem(kb({ myRole: undefined }), 'user')).not.toBeNull();
  });

  it('hands the card\'s topic to onOpenShare', async () => {
    const onOpenShare = vi.fn();
    const item = othersKb({ myRole: 'admin' });
    await userEvent.click((await shareItem(item, 'user', onOpenShare))!);
    expect(onOpenShare).toHaveBeenCalledTimes(1);
    expect(onOpenShare).toHaveBeenCalledWith(item, expect.anything());
  });
});

describe('PrivateKbCard leave item', () => {
  beforeEach(() => {
    vi.useRealTimers();
    Element.prototype.hasPointerCapture = vi.fn(() => false);
    Element.prototype.setPointerCapture = vi.fn();
    Element.prototype.releasePointerCapture = vi.fn();
    Element.prototype.scrollIntoView = vi.fn();
  });

  const renderMenu = (item: KnowledgeBase, systemRole = 'user') => render(
    <PrivateKbCard
      kb={item} currentUserId="user-1" systemRole={systemRole} removingKb={false} t={tFor('en')} language="en"
      onSelectKB={vi.fn()} onOpenShare={vi.fn()} onToggleFavorite={vi.fn()}
      onOpenSettings={vi.fn()} onRenameKB={vi.fn()} onDeleteKB={vi.fn()}
    />,
  );
  const trigger = () => screen.queryByRole('button', { name: new RegExp(`^${translations.kbActions.en}: `) });

  it('offers leave to a member', async () => {
    renderMenu(kb({ userId: 'user-9', visibility: 'public', myRole: 'view' }));
    await userEvent.click(trigger()!);
    const menu = within(await screen.findByRole('menu'));
    expect(menu.getByRole('menuitem', { name: `${translations.leaveTopic.en}…` })).toBeInTheDocument();
  });

  // A system admin sees a staged public topic without a kb_members row: the
  // server has no membership to leave (GET …/membership/impact answers 404).
  it('offers no leave without a membership', async () => {
    renderMenu(kb({ userId: 'user-9', visibility: 'public', isPublished: false, myRole: undefined }), 'admin');
    await userEvent.click(trigger()!);
    const menu = within(await screen.findByRole('menu'));
    expect(menu.queryByRole('menuitem', { name: `${translations.leaveTopic.en}…` })).toBeNull();
    expect(menu.queryByRole('menuitem', { name: `${translations.delete.en}…` })).toBeNull();
  });
});

// ORACLE: kbaccess.ResolveRole resolves a superadmin to owner on every topic;
// the badge names the role they hold, or „Superadmin" where they hold none.
describe('KbRoleBadge for a superadmin', () => {
  const t = tFor('de');
  const superadmin = { effectiveRole: 'owner', roleOrigin: 'superadmin' } as const;

  it('names the held viewer role, not the owner label', () => {
    render(<KbRoleBadge kb={kb({ ...superadmin, myRole: 'view', userId: 'other' })} t={t} />);
    expect(screen.getByText(t('kbRoleView'))).toBeInTheDocument();
    expect(screen.queryByText(t('kbRoleOwner'))).toBeNull();
  });

  it('names a superadmin holding no role „Superadmin"', () => {
    render(<KbRoleBadge kb={kb({ ...superadmin, myRole: undefined, userId: 'other' })} t={t} />);
    expect(screen.getByText(t('kbRoleSuperadmin'))).toBeInTheDocument();
    expect(screen.queryByText(t('kbRoleOwner'))).toBeNull();
  });
});

// ORACLE: the developer ruling of 2026-11-27 (canvas variant A) — on the
// card the Berechtigung is the first meta line, „Du bist {role}", not a
// badge in the title band or on the hairline.
describe('PrivateKbCard role meta line', () => {
  it('shows the role as the first meta line, outside the band and the hairline', () => {
    const t = tFor('de');
    render(
      <PrivateKbCard
        kb={kb({ myRole: 'edit', effectiveRole: 'edit', userId: 'other', category: { id: 'c1', name: 'Beschaffung', colorSlot: 1 } as KnowledgeBase['category'] })}
        currentUserId="user-1" systemRole="user" removingKb={false} t={t} language="de" showRole
        onSelectKB={vi.fn()} onOpenShare={vi.fn()} onToggleFavorite={vi.fn()} onOpenSettings={vi.fn()} onRenameKB={vi.fn()} onDeleteKB={vi.fn()}
      />,
    );
    const line = screen.getByTestId('kb-meta-role');
    expect(line).toHaveTextContent(`${t('kbCardRole')} ${t('kbRoleEdit')}`);
    expect(within(screen.getByTestId('kb-card-band')).queryByText(t('kbRoleEdit'))).toBeNull();
    expect(line.closest('[data-slot="card-hairline"]')).toBeNull();
    expect(line.parentElement?.firstElementChild).toBe(line);
  });

  // ORACLE: kbaccess.ResolveRole resolves a superadmin to owner everywhere;
  // the line names the role they hold, or „Superadmin" where they hold none.
  it.each([
    ['holding the viewer role', { myRole: 'view' as const }, 'kbRoleView'],
    ['holding no role', { myRole: undefined }, 'kbRoleSuperadmin'],
  ])('names a superadmin %s by that role, never the owner label', (_name, extra, key) => {
    const t = tFor('de');
    render(
      <PrivateKbCard
        kb={kb({ ...extra, effectiveRole: 'owner', roleOrigin: 'superadmin', userId: 'other' })}
        currentUserId="user-1" systemRole="superadmin" removingKb={false} t={t} language="de" showRole
        onSelectKB={vi.fn()} onOpenShare={vi.fn()} onToggleFavorite={vi.fn()} onOpenSettings={vi.fn()} onRenameKB={vi.fn()} onDeleteKB={vi.fn()}
      />,
    );
    expect(screen.getByTestId('kb-meta-role')).toHaveTextContent(`${t('kbCardRole')} ${t(key)}`);
    expect(screen.getByTestId('kb-meta-role')).not.toHaveTextContent(t('kbRoleOwner'));
  });

  it('has no role line where the view does not ask for it', () => {
    renderCard(kb({ myRole: 'edit', effectiveRole: 'edit', userId: 'other' }));
    expect(screen.queryByTestId('kb-meta-role')).toBeNull();
  });
});
