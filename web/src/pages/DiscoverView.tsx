import { Container, PageHeader, Stack } from '@ki4jlu/design-system';
import { useTheme } from '../contexts/ThemeContext';
import { AppChrome } from '../components/shell/AppChrome';
import KbCatalogPanel from '../components/topics/KbCatalogPanel';
import { TopicFilterBar } from '../components/topics/TopicFilterBar';
import { useTopicFilters } from '../hooks/useTopicFilters';
import type { KbRole } from '../types';

const CONTENT_ID = 'discover-content';

export interface DiscoverViewProps {
  onJoinTopic: (id: string) => Promise<KbRole | null>;
  onOpenKbById: (id: string) => void;
  /** Bumped when a topic was edited elsewhere (admin console): the catalog re-reads. */
  catalogRevision?: number;
}

export function DiscoverView({ onJoinTopic, onOpenKbById, catalogRevision }: DiscoverViewProps) {
  const { t } = useTheme();
  const filters = useTopicFilters();

  return (
    <AppChrome active="discover" contentId={CONTENT_ID}>
      <section id={CONTENT_ID} aria-label={t('discoverTopics')}>
        <Container>
          <Stack gap="lg" className="py-gutter md:py-margin-page">
            <PageHeader title={t('discoverTopics')} description={t('discoverTopicsDescription')} />
            <TopicFilterBar filters={filters} label={t('filterTopics')} showJoined showFavorites={false} />
            <KbCatalogPanel
              onJoinTopic={onJoinTopic}
              onOpenKb={onOpenKbById}
              topicFilter={filters.active}
              viewMode={filters.viewMode}
              revision={catalogRevision}
            />
          </Stack>
        </Container>
      </section>
    </AppChrome>
  );
}
