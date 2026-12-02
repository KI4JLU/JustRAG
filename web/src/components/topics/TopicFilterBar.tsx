import { FilterChips, PageToolbar, SegmentedControl } from '@ki4jlu/design-system';
import { LayoutGrid, List, Star } from 'lucide-react';
import { useTheme } from '../../contexts/ThemeContext';
import { useState } from 'react';
import { CategoryManagerModal } from './CategoryManagerModal';
import { categoryDotColor } from '../kbSettings/assistant/startPageModel';
import {
  FILTER_ALL, FILTER_FAVORITES, FILTER_PERSONAL, FILTER_SHARED,
  type TopicFilterState,
} from '../../hooks/useTopicFilters';

/* ---------------------------------------------------------------------------
 * The chip row every shell view mounts: „Alle · Favoriten · <Kategorien> · +".
 *
 * ONE COMPONENT FOR FOUR VIEWS, because the row is chrome rather than content:
 * a view that built its own would be free to order the chips differently or to
 * drop the „+", and the four pages would drift. `FilterChips` (design system
 * 0.32.0) owns the appearance and the ARIA; this file owns which chips exist
 * and what „+" does.
 *
 * „ALLE" AND „FAVORITEN" ARE ALWAYS FIRST and are not categories — their ids
 * are the two literals in `useTopicFilters`, which cannot collide with a UUID.
 * The user's categories follow in the server's order.
 *
 * THE VIEW TOGGLE SITS IN THE SAME ROW BUT NOT IN THE SAME GROUP. Visually it
 * is the right-hand end of one strip, which is what the developer asked for.
 * Semantically it is a second control: the chip group is named „Themen
 * filtern", and a card/list switch is not a filter — announcing it as one more
 * member of that group would be a lie to a screen reader. The row is the DS
 * `PageToolbar`: the chips are its `filters`, the switch and the page's action
 * its `actions`; it also decides how the row wraps on a narrow page.
 *
 * „+" OPENS THE CATEGORY MANAGER. It used to call `showPrompt` — one string,
 * create-only — which left a typo permanent and an unwanted category
 * unremovable, although the `PATCH` and `DELETE` endpoints existed the whole
 * time. A create-only control over a mutable list is a dead end, so the chip
 * opens `CategoryManagerModal` instead, which does all three.
 * ------------------------------------------------------------------------- */

export interface TopicFilterBarProps {
  filters: TopicFilterState;
  /**
   * „Persönlich" / „Geteilt", between „Favoriten" and the categories.
   *
   * „Mein Wissen" only, and that is the model rather than a layout choice: the
   * split is „does anyone else have this topic of mine", which is a question
   * only about topics you own. On „Geteiltes Wissen" every row is by definition
   * shared, so the pair would be one chip matching everything and one matching
   * nothing.
   */
  showOwnership?: boolean;
  /**
   * The „Favoriten" chip. Off on „Entdecken" only: the catalog lists topics to
   * subscribe to, and a favorite is a topic you already hold, starred.
   */
  showFavorites?: boolean;
  /** Names the group for a screen reader — the view says what is filtered. */
  label: string;
  /** The view's primary action at the row's end, after the view toggle („Neues Thema"). */
  action?: React.ReactNode;
}

export function TopicFilterBar({ filters, label, showOwnership = false, showFavorites = true, action }: TopicFilterBarProps) {
  const { t } = useTheme();

  const [managing, setManaging] = useState(false);

  return (
    <>
      <PageToolbar
        filters={(
          <FilterChips
            aria-label={label}
            value={filters.active}
            /* Pressing the ACTIVE chip clears it back to „Alle" (developer ruling).
               Handled here rather than in `FilterChips`, which stays „exactly one
               active": the component has no idea what an empty filter means, and on
               this row it is not empty at all — it is „Alle", a chip of its own.
               Pressing „Alle" while it is active is therefore a no-op, which is what
               a user pressing the state they are already in expects. */
            onValueChange={(next) => filters.setActive(next === filters.active ? FILTER_ALL : next)}
            onAdd={() => setManaging(true)}
            addLabel={t('manageCategories')}
            options={[
              { value: FILTER_ALL, label: t('filterAll') },
              ...(showFavorites
                ? [{
                    value: FILTER_FAVORITES,
                    label: t('filterFavorites'),
                    icon: <Star className="h-4 w-4" aria-hidden="true" />,
                  }]
                : []),
              ...(showOwnership
                ? [
                    { value: FILTER_PERSONAL, label: t('filterPersonal') },
                    { value: FILTER_SHARED, label: t('filterShared') },
                  ]
                : []),
              /* The platform's categories, in their palette colour (the slot their
                 cards and pills use). A category hidden in the category dialog has
                 no chip. The built-in filters stay neutral. */
              ...filters.systemCategories
                .filter(c => !filters.hiddenCategoryIds.has(c.id))
                .map(c => ({ value: c.id, label: c.name, color: categoryDotColor(c) })),
            ]}
          />
        )}
        actions={(
          <>
            <SegmentedControl
              aria-label={t('viewMode')}
              value={filters.viewMode}
              onValueChange={(v) => filters.setViewMode(v as 'card' | 'list')}
              /* Icon and label (developer mockup „Hairline", 30.10.2026). */
              options={[
                { value: 'card', label: t('viewModeCards'), icon: <LayoutGrid className="h-4 w-4" aria-hidden="true" />, showLabel: true },
                { value: 'list', label: t('viewModeList'), icon: <List className="h-4 w-4" aria-hidden="true" />, showLabel: true },
              ]}
            />
            {action}
          </>
        )}
      />
      <CategoryManagerModal
        show={managing}
        onClose={() => setManaging(false)}
        categories={filters.systemCategories}
        hiddenIds={filters.hiddenCategoryIds}
        onSetHidden={filters.setCategoryHidden}
      />
    </>
  );
}
