import axios from 'axios';
import type { Message } from '../types';
import { API_BASE_URL } from '../api';

/*
 * Wire types and calls of the group feedback (rating, feedback items) and the
 * publication process (checkup, proposal, expert review, admin queue) —
 * API.md § "Group feedback and publication". The server computes every
 * number; the views only render them.
 */

export interface Thresholds {
    minRatings: number;
    minAverage: number;
    maxOpenDays: number;
    ratingMaxAgeDays: number;
    reviewDays: number;
}

export interface RatingSummary {
    count: number;
    average: number;
    /** Ratings per star, index 0 = one star. */
    distribution: [number, number, number, number, number];
}

export interface AnswerSummary {
    positive: number;
    negative: number;
    withComment: number;
}

export interface FeedbackCause {
    fileId: string;
    fileName: string;
    negative: number;
    positive: number;
    outdated: number;
    importedAt?: string;
}

export interface FeedbackSummary {
    rating: RatingSummary;
    answers: AnswerSummary;
    /** The topic's chats and messages by everyone, deleted chats included (KB usage counters). */
    usage: { chats: number; messages: number };
    open: number;
    overdue: number;
    causes: FeedbackCause[];
    unsupported: number;
    thresholds: Thresholds;
}

export type FeedbackState = 'open' | 'resolved' | 'positive' | 'all';
export type ResolutionAction = 'source_updated' | 'rule_added' | 'start_page_changed' | 'no_change' | 'other';
export const RESOLUTION_ACTIONS: readonly ResolutionAction[] = ['source_updated', 'rule_added', 'start_page_changed', 'no_change', 'other'];

export interface FeedbackItem {
    /** `a:<message id>` (answer) or `r:<rating id>` (rating); never a person. */
    id: string;
    kind: 'answer' | 'rating';
    rating?: 'positive' | 'negative';
    stars?: number;
    reason?: string;
    comment?: string;
    reporterName?: string;
    shared: boolean;
    question?: string;
    createdAt: string;
    resolvedAt?: string;
    resolution?: ResolutionAction;
    open: boolean;
    overdue: boolean;
}

export interface CitedFile {
    index: number;
    fileId: string;
    fileName: string;
    pages?: number[];
    negative: number;
    positive: number;
    importedAt?: string;
}

export interface FeedbackItemDetail extends FeedbackItem {
    answer?: string;
    sources?: CitedFile[];
    roleId?: string;
    settingsVersion?: number;
    snapshot?: SnapshotSummary;
    relatedOpen: string[];
}

export interface MyRating {
    stars?: number;
    comment?: string;
    updatedAt?: string;
    /** False without a rating or when it is too old to count: the card asks to renew it. */
    current: boolean;
    chatCount: number;
    /** A published public topic the caller has not joined: joining comes before rating. */
    joinRequired?: boolean;
    /** A public topic the caller joined themselves while it is not published: rating waits for publication. */
    notPublishedReadOnly?: boolean;
    /** False for the people who run the topic (effective role admin or owner): their rating does not count. */
    counts: boolean;
}

export type RuleId = 'name' | 'description' | 'category' | 'documents' | 'failed_files' | 'ratings' | 'average' | 'open_feedback';

export interface CheckupRule {
    id: RuleId;
    group: 'content' | 'testing';
    met: boolean;
    value?: number;
    threshold?: number;
    detail?: string;
    items?: string[];
    /** Why the name rule is unmet: still the default, marked as a test, or names a person. */
    reason?: 'missing' | 'test' | 'person';
}

export interface Checkup {
    rules: CheckupRule[];
    met: number;
    total: number;
    ready: boolean;
    rating: RatingSummary;
    answers: AnswerSummary;
    open: number;
    overdue: number;
    signals: { activeUsers: number; chats: number; members: number; unrated: number };
    content: {
        name: string;
        description: string;
        headerText: string;
        categories: string[];
        fileCount: number;
        lastIngestedAt?: string;
        failedFiles: string[];
        failedCount: number;
    };
    thresholds: Thresholds;
}

export interface Person {
    id: string;
    name: string;
}

export type ProposalStatus = 'submitted' | 'in_review' | 'review_requested' | 'accepted' | 'declined' | 'withdrawn';
export const OPEN_STATUSES: readonly ProposalStatus[] = ['submitted', 'in_review', 'review_requested'];
export type Recommendation = 'recommend' | 'recommend_with_changes' | 'not_recommend';

export interface Review {
    id: string;
    reviewer: Person;
    requestedBy?: Person;
    note?: string;
    dueAt: string;
    recommendation?: Recommendation;
    comment?: string;
    submittedAt?: string;
    endedAt?: string;
    createdAt: string;
}

export interface Proposal {
    id: string;
    kbId: string;
    kbName: string;
    status: ProposalStatus;
    note?: string;
    /** The category the proposer chose; accepting links it as the topic's only category. */
    category?: string;
    /** Same name as `category` while no category of that name exists (accepting creates it). */
    newCategory?: string;
    declineReason?: string;
    proposedBy?: Person;
    assignedAdmin?: Person;
    decidedBy?: Person;
    decidedAt?: string;
    createdAt: string;
    updatedAt: string;
    reviews?: Review[];
    reviewCount: number;
    reviewsSubmitted: number;
    reviewDueAt?: string;
}

export interface PublicationView {
    visibility: 'private' | 'public';
    isPublished: boolean;
    checkup: Checkup;
    proposal: Proposal | null;
    canPropose: boolean;
}

export interface CheckupSummary {
    met: number;
    total: number;
    ready: boolean;
    rating: RatingSummary;
    failed: RuleId[];
}

export interface QueueItem extends Proposal {
    checkup: CheckupSummary;
}

export interface MyReview {
    id: string;
    proposalId: string;
    note?: string;
    dueAt: string;
    requestedBy?: Person;
    createdAt: string;
}

const kb = (id: string) => `${API_BASE_URL}/api/kb/${id}`;
const admin = `${API_BASE_URL}/api/admin/publication-proposals`;

export const isOpenStatus = (s: ProposalStatus) => OPEN_STATUSES.includes(s);

// Rating (members)
export const fetchMyRating = (kbId: string) => axios.get<MyRating>(`${kb(kbId)}/rating`).then(r => r.data);
export const saveRating = (kbId: string, stars: number, comment: string) =>
    axios.put<MyRating>(`${kb(kbId)}/rating`, { stars, comment: comment.trim() || undefined }).then(r => r.data);

// Feedback (owner, KB admins)
export const fetchFeedbackSummary = (kbId: string) => axios.get<FeedbackSummary>(`${kb(kbId)}/feedback/summary`).then(r => r.data);
/** One page of the feedback list, newest first; `nextCursor` fetches the next one. */
export interface FeedbackItemsPage { items: FeedbackItem[]; nextCursor?: string }
export const fetchFeedbackItems = (kbId: string, state: FeedbackState, cursor?: string) =>
    axios.get<FeedbackItemsPage>(`${kb(kbId)}/feedback/items`, { params: { state, cursor, limit: 50 } }).then(r => r.data);
export const fetchFeedbackItem = (kbId: string, itemId: string) =>
    axios.get<FeedbackItemDetail>(`${kb(kbId)}/feedback/items/${encodeURIComponent(itemId)}`).then(r => r.data);
/** How many items one resolve call may close (POST …/feedback/resolve). */
export const MAX_RESOLVE_ITEMS = 200;

/**
 * The items one resolve call closes: the item, plus its related open items
 * when asked, capped at MAX_RESOLVE_ITEMS (the API's limit). The server lists
 * at most that many related items already; the cap keeps the request valid
 * whatever it sends.
 */
export function resolveIds(item: Pick<FeedbackItemDetail, 'id' | 'relatedOpen'>, withRelated: boolean): string[] {
    return withRelated ? [item.id, ...item.relatedOpen.slice(0, MAX_RESOLVE_ITEMS - 1)] : [item.id];
}
export const resolveFeedback = (kbId: string, body: { itemIds: string[]; action: ResolutionAction; note: string; notify: boolean }) =>
    axios.post<{ resolved: number }>(`${kb(kbId)}/feedback/resolve`, body).then(r => r.data);
export const remindRaters = (kbId: string) =>
    axios.post<{ notified: number; nextAt: string }>(`${kb(kbId)}/rating/remind`).then(r => r.data);

// Publication (owner, KB admins)
export const fetchPublication = (kbId: string) => axios.get<PublicationView>(`${kb(kbId)}/publication`).then(r => r.data);
export const proposePublication = (kbId: string, note: string, newCategory: string) =>
    axios.post<Proposal>(`${kb(kbId)}/publication/proposal`, { note, newCategory }).then(r => r.data);
export const withdrawProposal = (kbId: string) => axios.post(`${kb(kbId)}/publication/proposal/withdraw`);

// Expert review (the reviewer)
export const fetchMyReview = (kbId: string) => axios.get<MyReview>(`${kb(kbId)}/publication/review`).then(r => r.data);
export const submitReview = (kbId: string, recommendation: Recommendation, comment: string) =>
    axios.post(`${kb(kbId)}/publication/review`, { recommendation, comment });

// Admin queue
/** One page of the admins' queue, newest first; `nextCursor` fetches the next one. */
export const fetchQueue = (state: 'open' | 'decided', cursor?: string) =>
    axios.get<{ items: QueueItem[]; nextCursor?: string }>(admin, { params: { state, cursor } }).then(r => r.data);
export const fetchOpenCount = () => axios.get<{ open: number }>(`${admin}/count`).then(r => r.data.open);
export const fetchProposal = (id: string) =>
    axios.get<{ proposal: Proposal; checkup: Checkup }>(`${admin}/${id}`).then(r => r.data);
export const claimProposal = (id: string) => axios.post(`${admin}/${id}/claim`);
export const acceptProposal = (id: string) => axios.post(`${admin}/${id}/accept`);
export const declineProposal = (id: string, reason: string) => axios.post(`${admin}/${id}/decline`, { reason });
/** `alreadyAsked`: user ids who already have a review on this proposal and were not asked again. */
export const requestReviews = (id: string, userIds: string[], dueDays: number, note: string) =>
    axios.post<{ requested: number; alreadyAsked: string[] }>(`${admin}/${id}/reviews`, { userIds, dueDays, note }).then(r => r.data);
export const remindReviewer = (id: string, reviewId: string) => axios.post(`${admin}/${id}/reviews/${reviewId}/remind`);
export const fetchGlobalChecks = () =>
    axios.get<Record<string, CheckupSummary>>(`${API_BASE_URL}/api/admin/global-kbs/checkup`).then(r => r.data);

export interface SnapshotSummary {
    questions: number;
    answers: number;
    sources: number;
    createdAt: string;
    settingsVersion?: number;
}

export interface FeedbackSnapshot extends SnapshotSummary {
    /** The rater saw the answers without sources; the copy keeps them. */
    citationsHidden?: boolean;
    messages: (Omit<Message, 'sources'> & { sources: Message['sources'] | null })[];
}

export async function fetchTopicSnapshot(kbId: string, itemId: string, signal: AbortSignal) {
    const { data } = await axios.get<FeedbackSnapshot>(`${API_BASE_URL}/api/kb/${kbId}/feedback/items/${encodeURIComponent(itemId)}/snapshot`, { signal });
    return data;
}

/** The topic's update interval and the dates the „Veröffentlichung" section shows. */
export interface TopicFreshness {
    /** null: no reminder and no due date (only a private topic nobody else is a member of). */
    updateIntervalMonths: number | null;
    /** Shared or public: the topic must have an interval (6 months unless chosen). */
    updateIntervalRequired: boolean;
    /** Somebody besides the owner is a member. */
    shared: boolean;
    /** Active members without expert reviewers' temporary access. */
    userCount: number;
    /** When the topic was last made public; absent for one published before that was recorded. */
    publishedAt?: string;
    /** The last completed source ingestion: the update reminder counts from it. */
    lastUpdatedAt?: string;
}

export async function fetchUpdateInterval(kbId: string, signal: AbortSignal) {
    const { data } = await axios.get<TopicFreshness>(`${API_BASE_URL}/api/kb/${kbId}/update-interval`, { signal });
    return data;
}

export async function saveUpdateInterval(kbId: string, updateIntervalMonths: number | null) {
    const { data } = await axios.put<TopicFreshness>(`${API_BASE_URL}/api/kb/${kbId}/update-interval`, { updateIntervalMonths });
    return data;
}
