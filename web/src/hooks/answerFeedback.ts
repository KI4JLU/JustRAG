import axios from 'axios';
import type { FeedbackDetails } from '../types';
import { userErrorMessage } from '../utils/userErrors';

type Translator = (key: string) => string;

interface Toasts {
  success: (message: string) => void;
  error: (message: string) => void;
}

/** The confirmation for a sent answer feedback; none when it was taken back. */
export function feedbackSentKey(feedback: 'positive' | 'negative' | null, details?: FeedbackDetails, comment?: string): string | null {
  if (feedback === null) return null;
  if (details?.technicalKind) return 'feedbackTechSent';
  // A thumbs-up is saved on the click; its comment follows as a second send.
  if (feedback === 'positive' && comment) return 'feedbackCommentSent';
  return 'feedbackSent';
}

/**
 * Sends answer feedback to `url` and confirms it with a toast: thanks for a
 * rating, a note that the report reached the admins for a technical one, an
 * error when it failed. Returns whether it was stored.
 */
export async function submitAnswerFeedback(
  url: string,
  feedback: 'positive' | 'negative' | null,
  comment: string | undefined,
  details: FeedbackDetails | undefined,
  toast: Toasts,
  t: Translator,
): Promise<boolean> {
  try {
    await axios.post(url, {
      feedback,
      ...(comment !== undefined ? { comment } : {}),
      ...(details?.reason ? { reason: details.reason } : {}),
      ...(details?.copyChat ? { copyChat: true } : {}),
      ...(details?.named ? { named: true } : {}),
      ...(details?.technicalKind ? { technicalKind: details.technicalKind } : {}),
    });
  } catch (error: unknown) {
    console.error('Failed to submit feedback', error);
    toast.error(userErrorMessage(error, t, { fallbackKey: 'feedbackError' }));
    return false;
  }
  const key = feedbackSentKey(feedback, details, comment);
  if (key) toast.success(t(key));
  return true;
}
