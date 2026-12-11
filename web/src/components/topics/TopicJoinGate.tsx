import { useEffect, useMemo, useState } from 'react';
import axios from 'axios';
import { API_BASE_URL } from '../../api';
import type { KbCatalogEntry, KnowledgeBase } from '../../types';
import { TopicJoinDialog } from './TopicJoinDialog';

interface TopicJoinGateProps {
    /** The open topic; the caller mounts the gate only while it requires a join. */
    kb: KnowledgeBase;
    onJoin: () => Promise<unknown>;
    /** Closing without joining leaves the topic. */
    onLeave: () => void;
}

/**
 * The join card in front of a published public topic opened by its address — a shared link,
 * a bookmark, a chat of a topic the person left — just as „Entdecken" shows it before opening.
 * The topic row carries everything but who runs the topic; that comes from the catalog row.
 */
export function TopicJoinGate({ kb, onJoin, onLeave }: TopicJoinGateProps) {
    const [people, setPeople] = useState<Pick<KbCatalogEntry, 'createdBy' | 'admins'> | null>(null);
    const [busy, setBusy] = useState(false);

    useEffect(() => {
        const controller = new AbortController();
        // The catalog has no id filter: search by name, take the exact id, and
        // ask for a full page (kbcatalog.MaxLimit) so a common name still finds it.
        const params = new URLSearchParams({ q: kb.name, limit: '200' });
        axios.get<KbCatalogEntry[]>(`${API_BASE_URL}/api/kb/catalog?${params}`, { signal: controller.signal })
            .then(res => {
                const row = Array.isArray(res.data) ? res.data.find(entry => entry.id === kb.id) : undefined;
                if (row) setPeople({ createdBy: row.createdBy, admins: row.admins });
            })
            // The card reads without the names.
            .catch(() => {});
        return () => controller.abort();
    }, [kb.id, kb.name]);

    const entry = useMemo<KbCatalogEntry>(() => ({
        id: kb.id,
        name: kb.name,
        description: kb.description,
        joined: false,
        myRole: null,
        categoryIds: kb.category ? [kb.category.id] : [],
        isFavorite: kb.isFavorite ?? false,
        userCategoryIds: kb.userCategoryIds ?? [],
        fileCount: kb.fileCount,
        lastIngestedAt: kb.lastIngestedAt ?? null,
        memberCount: kb.memberCount,
        ...people,
    }), [kb, people]);

    const join = async () => {
        setBusy(true);
        try {
            await onJoin();
        } finally {
            setBusy(false);
        }
    };

    return <TopicJoinDialog entry={entry} category={kb.category ?? null} busy={busy} onJoin={() => void join()} onClose={onLeave} />;
}
