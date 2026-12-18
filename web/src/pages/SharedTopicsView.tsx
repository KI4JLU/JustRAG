import { useMemo } from 'react';
import type { KnowledgeBase } from '../types';
import { useTheme } from '../contexts/ThemeContext';
import { useAuth } from '../contexts/AuthContext';
import { useAppNav } from '../contexts/AppNavContext';
import { splitKbsByOwnership } from '../utils/kbAccess';
import { AppChrome } from '../components/shell/AppChrome';
import { KbListHeader, PrivateKbCard } from '../components/topics/KbCard';
import { Button } from '@ki4jlu/design-system';
import { Plus, Users } from 'lucide-react';
import { TopicGridPage } from '../components/topics/TopicGridPage';
import { TopicFilterBar } from '../components/topics/TopicFilterBar';
import { TopicListEmptyState, TopicsEmptyState } from '../components/topics/TopicsEmptyState';
import { favoritesFirst, useTopicFilters } from '../hooks/useTopicFilters';
import { useKbOrder } from '../hooks/useKbOrder';
import { useKbSortable } from '../hooks/useKbSortable';

/** Anchors the skip link; must match the `contentId` handed to `AppChrome`. */
const CONTENT_ID = 'shared-topics-content';

export interface SharedTopicsViewProps {
  /** `GET /api/kb` — split here; only the shared half is shown. */
  kbs: KnowledgeBase[];
  /** `GET /api/kb/global` — the public topics the user joined. */
  globalKbs: KnowledgeBase[];
  /** The lists have not arrived yet; no empty state until they have. */
  loading?: boolean;
  /** The first fetch failed: the page says so and offers `onRetryLoad`. */
  loadFailed?: boolean;
  onRetryLoad?: () => void;
  onSelectKB: (kb: KnowledgeBase) => void;
  onDeleteKB: (kb: KnowledgeBase, e: React.MouseEvent) => void;
  removingKb: boolean;
  onRenameKB: (kb: KnowledgeBase, e: React.MouseEvent) => void;
  onToggleFavorite: (kb: KnowledgeBase, e?: React.MouseEvent) => void;
}

export function SharedTopicsView({
  kbs,
  globalKbs,
  loading = false,
  loadFailed = false,
  onRetryLoad,
  onSelectKB,
  onDeleteKB,
  removingKb,
  onRenameKB,
  onToggleFavorite,
}: SharedTopicsViewProps) {
  const { language, t } = useTheme();
  const { user } = useAuth();
  // The same jump the „Entdecken" nav row uses — one destination, one handler.
  // „Teilen" (a shared topic the caller administers) opens its
  // Thema-Einstellungen on Mitglieder, as on „Mein Wissen".
  const { onViewDiscover, onOpenTopicSettings } = useAppNav();
  const handleShare = (kb: KnowledgeBase, e: React.MouseEvent) => {
    e.stopPropagation();
    onOpenTopicSettings(kb, 'members');
  };
  // „Einstellungen" opens it on Startseite.
  const handleSettings = (kb: KnowledgeBase, e: React.MouseEvent) => {
    e.stopPropagation();
    onOpenTopicSettings(kb, 'start');
  };

  // Combine private shares with public memberships.
  const sharedKbs = useMemo(() => {
    const shared = splitKbsByOwnership(kbs).sharedKbs;
    const ids = new Set(shared.map(kb => kb.id));
    return [...shared, ...globalKbs.filter(kb => !ids.has(kb.id))];
  }, [kbs, globalKbs]);

  const filters = useTopicFilters();
  // The user's own order (dragged in card or list view), then the chip filter.
  const order = useKbOrder('shared');
  const ordered = useMemo(() => order.apply(sharedKbs), [order, sharedKbs]);
  const displayed = useMemo(() => filters.apply(ordered, true), [filters, ordered]);
  // Favorites on lines of their own above the rest.
  const all = useMemo(() => favoritesFirst(ordered), [ordered]);
  const favorites = useMemo(() => displayed.filter(kb => kb.isFavorite === true), [displayed]);
  const rest = useMemo(() => displayed.filter(kb => kb.isFavorite !== true), [displayed]);
  // Dragged into the other group, a topic is (un)favorited.
  const sortable = useKbSortable({ order, favorites, rest, all, onToggleFavorite });

  const renderCard = (kb: KnowledgeBase) => (
    <PrivateKbCard
      key={kb.id}
      kb={kb}
      currentUserId={user?.id}
      systemRole={user?.role}
      removingKb={removingKb}
      t={t}
      language={language}
      onSelectKB={onSelectKB}
      onOpenShare={handleShare}
      onToggleFavorite={onToggleFavorite}
      compact={filters.viewMode === 'list'}
      showRole
      onOpenSettings={handleSettings}
      onRenameKB={onRenameKB}
      onDeleteKB={onDeleteKB}
    />
  );

  return (
    <AppChrome active="shared-topics" contentId={CONTENT_ID}>
      <TopicGridPage
        id={CONTENT_ID}
        title={t('sharedTopics')}
        description={t('sharedTopicsDescription')}
        filterBar={(
          <TopicFilterBar
            filters={filters}
            label={t('filterTopics')}
            showSharedVisibility
            action={(
              <Button size="toolbar" className="shrink-0" onClick={onViewDiscover}>
                <Plus className="size-4" aria-hidden="true" /> {t('addTopic')}
              </Button>
            )}
          />
        )}
        emptyState={(
          <TopicListEmptyState
            total={sharedKbs.length}
            shown={displayed.length}
            loading={loading}
            loadFailed={loadFailed}
            onRetryLoad={onRetryLoad}
            filters={filters}
            none={(
              <TopicsEmptyState
                icon={<Users />}
                title={t('sharedTopicsEmptyTitle')}
                description={t('sharedTopicsEmptyBody')}
                action={(
                  <Button variant="outline" onClick={onViewDiscover}>
                    <Plus className="size-4" aria-hidden="true" /> {t('addTopic')}
                  </Button>
                )}
              />
            )}
          />
        )}
        listHeader={<KbListHeader t={t} showRole />}
        viewMode={filters.viewMode}
        // One height for every card, across rows (KI-843).
        uniformRows
        sortable={sortable}
        pinned={{
          label: t('kbGroupFavorites'),
          restLabel: t('kbGroupOthers'),
          items: favorites.map(renderCard),
        }}
        items={rest.map(renderCard)}
      />
    </AppChrome>
  );
}
