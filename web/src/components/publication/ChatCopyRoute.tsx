import { useCallback } from 'react';
import { useRouter } from '@tanstack/react-router';
import { fetchTopicSnapshot } from '../../publication/api';
import { fetchTechSnapshot } from '../../publication/techReports';
import { useAppNavigate, type ChatCopyTarget } from '../../routing/navigation';
import { ChatCopyView } from './ChatCopyView';

/**
 * A chat copy's URL as its view. Back returns to where it was opened (the
 * topic's feedback or the admin console's reports); a copy opened from a link
 * has no such page behind it and goes to the topic, or the overview.
 */
export function ChatCopyRoute({ route }: { route: ChatCopyTarget }) {
    const router = useRouter();
    const navigate = useAppNavigate();
    const topicId = route.view === 'feedback-copy' ? route.topicId : null;
    const first = route.view === 'feedback-copy' ? route.itemId : route.groupId;
    const second = route.view === 'feedback-copy' ? null : route.reportId;
    const load = useCallback((signal: AbortSignal) => (topicId
        ? fetchTopicSnapshot(topicId, first, signal)
        : fetchTechSnapshot(first, second!, signal)), [topicId, first, second]);
    const onBack = useCallback(() => {
        if (router.history.canGoBack()) router.history.back();
        else navigate(topicId ? { view: 'kb', kbId: topicId } : { view: 'my-topics' }, { replace: true });
    }, [router, navigate, topicId]);
    return <ChatCopyView key={`${first}/${second}`} load={load} onBack={onBack} />;
}
