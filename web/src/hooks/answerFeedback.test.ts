import { afterEach, describe, expect, it, vi } from 'vitest';
import axios from 'axios';
import { feedbackSentKey, submitAnswerFeedback } from './answerFeedback';

vi.mock('axios');

const t = (key: string) => key;

function toasts() {
  return { success: vi.fn(), error: vi.fn() };
}

afterEach(() => vi.resetAllMocks());

describe('submitAnswerFeedback', () => {
  it('thanks for a rating once it is stored', async () => {
    vi.mocked(axios.post).mockResolvedValue({ data: {} });
    const toast = toasts();
    const ok = await submitAnswerFeedback('/fb', 'negative', 'falsch', { reason: 'wrong', copyChat: true }, toast, t);
    expect(ok).toBe(true);
    expect(axios.post).toHaveBeenCalledWith('/fb', { feedback: 'negative', comment: 'falsch', reason: 'wrong', copyChat: true });
    expect(toast.success).toHaveBeenCalledWith('feedbackSent');
    expect(toast.error).not.toHaveBeenCalled();
  });

  it('says a technical report was sent', async () => {
    vi.mocked(axios.post).mockResolvedValue({ data: {} });
    const toast = toasts();
    await submitAnswerFeedback('/fb', 'negative', undefined, { reason: 'technical', technicalKind: 'truncated', copyChat: true }, toast, t);
    expect(toast.success).toHaveBeenCalledWith('feedbackTechSent');
  });

  it('confirms nothing when the feedback is taken back', async () => {
    vi.mocked(axios.post).mockResolvedValue({ data: {} });
    const toast = toasts();
    await submitAnswerFeedback('/fb', null, undefined, undefined, toast, t);
    expect(toast.success).not.toHaveBeenCalled();
  });

  it('shows an error and no thanks when sending fails', async () => {
    vi.mocked(axios.post).mockRejectedValue(new Error('offline'));
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const toast = toasts();
    const ok = await submitAnswerFeedback('/fb', 'positive', undefined, undefined, toast, t);
    expect(ok).toBe(false);
    expect(toast.success).not.toHaveBeenCalled();
    expect(toast.error).toHaveBeenCalledWith('feedbackError');
  });
});

describe('feedbackSentKey', () => {
  it('picks the report text only for technical feedback', () => {
    expect(feedbackSentKey('positive')).toBe('feedbackSent');
    expect(feedbackSentKey('negative', { reason: 'wrong' })).toBe('feedbackSent');
    expect(feedbackSentKey('negative', { reason: 'technical', technicalKind: 'other' })).toBe('feedbackTechSent');
    expect(feedbackSentKey(null)).toBeNull();
    // The thumb was thanked already; the comment after it gets its own text.
    expect(feedbackSentKey('positive', undefined, 'Super')).toBe('feedbackCommentSent');
    expect(feedbackSentKey('negative', { reason: 'wrong' }, 'falsch')).toBe('feedbackSent');
  });
});
