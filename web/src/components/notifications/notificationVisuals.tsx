import {
  CircleCheck, CircleX, ClipboardCheck, FolderSync, Globe, Inbox, MessageSquare, Star, Megaphone, MessageSquareShare, Rss, Sparkles, Telescope, TriangleAlert, UserCog, UserMinus, UserPlus, Bell,
} from 'lucide-react';
import type { ReactNode } from 'react';
import type { NotificationCategory } from '../../notifications/api';

/* The type's icon tile: glyph and tone (DS `IconTile` tones). */

type Tone = 'primary' | 'neutral' | 'info' | 'success' | 'error' | 'warning';

const VISUALS: Record<string, { icon: ReactNode; tone: Tone }> = {
  kb_updated: { icon: <FolderSync aria-hidden="true" />, tone: 'primary' },
  source_updated: { icon: <Rss aria-hidden="true" />, tone: 'neutral' },
  kb_shared: { icon: <UserPlus aria-hidden="true" />, tone: 'info' },
  kb_role_changed: { icon: <UserCog aria-hidden="true" />, tone: 'info' },
  kb_removed: { icon: <UserMinus aria-hidden="true" />, tone: 'neutral' },
  chat_shared: { icon: <MessageSquareShare aria-hidden="true" />, tone: 'info' },
  ingest_completed: { icon: <CircleCheck aria-hidden="true" />, tone: 'success' },
  ingest_failed: { icon: <TriangleAlert aria-hidden="true" />, tone: 'error' },
  research_completed: { icon: <Telescope aria-hidden="true" />, tone: 'success' },
  research_failed: { icon: <TriangleAlert aria-hidden="true" />, tone: 'error' },
  feedback_received: { icon: <MessageSquare aria-hidden="true" />, tone: 'primary' },
  feedback_resolved: { icon: <CircleCheck aria-hidden="true" />, tone: 'success' },
  kb_update_due: { icon: <FolderSync aria-hidden="true" />, tone: 'warning' },
  tech_report_received: { icon: <Inbox aria-hidden="true" />, tone: 'info' },
  tech_report_reviewing: { icon: <Telescope aria-hidden="true" />, tone: 'info' },
  tech_report_resolved: { icon: <CircleCheck aria-hidden="true" />, tone: 'success' },
  rating_requested: { icon: <Star aria-hidden="true" />, tone: 'warning' },
  publication_proposed: { icon: <Inbox aria-hidden="true" />, tone: 'info' },
  publication_review_requested: { icon: <ClipboardCheck aria-hidden="true" />, tone: 'info' },
  publication_recommendation: { icon: <MessageSquare aria-hidden="true" />, tone: 'neutral' },
  publication_review_due: { icon: <ClipboardCheck aria-hidden="true" />, tone: 'warning' },
  publication_accepted: { icon: <Globe aria-hidden="true" />, tone: 'success' },
  publication_declined: { icon: <CircleX aria-hidden="true" />, tone: 'error' },
  announcement: { icon: <Megaphone aria-hidden="true" />, tone: 'warning' },
  release: { icon: <Sparkles aria-hidden="true" />, tone: 'warning' },
};

const FALLBACK = { icon: <Bell aria-hidden="true" />, tone: 'neutral' as Tone };

export const notificationVisual = (type: string) => VISUALS[type] ?? FALLBACK;

/** The category chip's dot colour (page filter), on the DS status tokens. */
export const CATEGORY_COLORS: Record<NotificationCategory, string> = {
  topics: 'var(--color-primary)',
  shares: 'var(--color-secondary)',
  processing: 'var(--color-success)',
  announcements: 'var(--color-warning)',
};
