import axios from 'axios';
import { API_BASE_URL } from '../api';
import type { FeedbackDetails, Message, MessageSource, MessageVerification, StructuredTable, MessageConflict, MessageAttachment, TrajectoryEvent } from '../types';

export interface RawChatMessage {
  id: string;
  createdAt?: string;
  parentMessageId?: string | null;
  role: 'user' | 'ai';
  content: string;
  sources?: string | MessageSource[];
  isEnhanced?: boolean;
  reasoning?: string;
  feedback?: 'positive' | 'negative' | null;
  feedbackReason?: FeedbackDetails['reason'];
  feedbackShared?: boolean;
  verification?: MessageVerification | null;
  traceId?: string | null;
  structured_table?: StructuredTable | null;
  conflicts?: MessageConflict[];
  attachments?: MessageAttachment[];
  toolApprovals?: Message['toolApprovals'];
  trajectory?: TrajectoryEvent[];
  turnStatus?: Message['turnStatus'];
  turnReason?: Message['turnReason'];
  followUpQuestions?: string[];
}

export async function fetchChatMessages(chatId: string, signal?: AbortSignal): Promise<Message[]> {
  const url = `${API_BASE_URL}/api/chats/${encodeURIComponent(chatId)}/messages`;
  const res = await axios.get<RawChatMessage[]>(url, ...(signal ? [{ signal }] : []));
  return res.data.map((m) => ({
    id: m.id,
    createdAt: m.createdAt,
    parentMessageId: m.parentMessageId || undefined,
    role: m.role,
    content: m.content,
    sources: typeof m.sources === 'string' ? (() => { try { return JSON.parse(m.sources as string); } catch { return []; } })() : m.sources,
    isEnhanced: m.isEnhanced,
    reasoning: m.reasoning,
    feedback: m.feedback,
    ...(m.feedbackReason ? { feedbackReason: m.feedbackReason } : {}),
    ...(m.feedbackShared ? { feedbackShared: true } : {}),
    verification: m.verification ?? null,
    traceId: m.traceId ?? null,
    structured_table: m.structured_table ?? null,
    conflicts: m.conflicts,
    turnStatus: m.turnStatus,
    turnReason: m.turnReason,
    followUpQuestions: m.followUpQuestions,
    ...(m.role === 'user' && m.toolApprovals?.length && { toolApprovals: m.toolApprovals }),
    ...(m.trajectory?.length ? { trajectory: m.trajectory } : {}),
    ...(m.attachments?.length ? { attachments: m.attachments } : {}),
  }));
}

