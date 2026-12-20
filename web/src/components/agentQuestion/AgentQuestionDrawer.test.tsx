import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { Button, PromptInput } from '@ki4jlu/design-system';
import { AgentQuestionDrawer, ANSWER_FIELD_ATTR } from './AgentQuestionDrawer';
import { QuestionActions, QuestionAnswerTextarea } from './AgentQuestionComposer';
import { clearQuestionState, readQuestionState } from './questionDrafts';
import { useQuestionAnswering, type OpenQuestion } from './useQuestionAnswering';
import type { FormQuestion } from './questionForm';
import { createComposerDraft } from '../../hooks/composerDraft';
import { translations } from '../../i18n/translations';

const de = (key: string) => translations[key as keyof typeof translations]?.de ?? key;
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: de, language: 'de' }) }));
const info = vi.fn();
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ info, error: vi.fn() }) }));

const question = (id: string, multiSelect = false, count = 3): FormQuestion => ({
  id, header: `Kopf ${id}`, question: `Frage ${id}?`, multiSelect,
  options: Array.from({ length: count }, (_, i) => ({ label: `${id} Option ${i + 1}`, description: `Beschreibung ${i + 1}` })),
});

function Harness({ questions, onAnswer, onSkip }: { questions: FormQuestion[]; onAnswer: OpenQuestion['onAnswer']; onSkip: () => void }) {
  const [draft] = useState(() => createComposerDraft('chat'));
  const answering = useQuestionAnswering({ id: 'pause', questions, busy: false, onAnswer, onSkip }, draft)!;
  return <>
    <Button type="button">Woanders</Button>
    <AgentQuestionDrawer answering={answering} />
    <PromptInput onSubmit={() => answering.advance()}>
      <QuestionAnswerTextarea answering={answering} />
      <QuestionActions answering={answering} />
    </PromptInput>
    <output data-testid="chat-draft">{draft.get()}</output>
  </>;
}

const field = () => document.querySelector<HTMLTextAreaElement>(`[${ANSWER_FIELD_ATTR}]`)!;
const option = (name: RegExp) => screen.getByRole('button', { name });

// Oracle: t3code's ComposerPendingUserInputPanel*.browser.test.tsx, the behaviour checklist.
describe('AgentQuestionDrawer', () => {
  const onAnswer = vi.fn();
  const onSkip = vi.fn();
  beforeEach(() => {
    vi.useFakeTimers();
    onAnswer.mockClear();
    onSkip.mockClear();
    info.mockClear();
  });
  afterEach(() => {
    vi.useRealTimers();
    clearQuestionState('pause');
  });

  it('picks an option with ⌥1 / Alt+1 from the answer field while bare digits type', () => {
    render(<Harness questions={[question('q1', true)]} onAnswer={onAnswer} onSkip={onSkip} />);
    expect(option(/q1 Option 1/)).toHaveTextContent(/^q1 Option 1Beschreibung 11$/);
    act(() => field().focus());
    expect(option(/q1 Option 1/).textContent).toMatch(/(⌥|Alt\+)1$/);
    fireEvent.keyDown(field(), { key: '¡', code: 'Digit1', altKey: true });
    expect(option(/q1 Option 1/)).toHaveAttribute('aria-pressed', 'true');
    fireEvent.keyDown(field(), { key: '1', code: 'Digit1', metaKey: true });
    fireEvent.keyDown(field(), { key: '!', code: 'Digit1', altKey: true, shiftKey: true });
    expect(option(/q1 Option 1/)).toHaveAttribute('aria-pressed', 'true');
    act(() => screen.getByRole('button', { name: 'Woanders' }).focus());
    expect(option(/q1 Option 1/).textContent).toMatch(/[^+⌥]1$/);
  });

  it('a bare digit outside a field picks; folded, it does not', () => {
    render(<Harness questions={[question('q1', true)]} onAnswer={onAnswer} onSkip={onSkip} />);
    const elsewhere = screen.getByRole('button', { name: 'Woanders' });
    fireEvent.keyDown(elsewhere, { key: '2', code: 'Digit2' });
    expect(option(/q1 Option 2/)).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(screen.getByTitle(de('agentQuestionCollapse')));
    expect(screen.queryByRole('button', { name: /q1 Option 1/ })).toBeNull();
    expect(screen.getByText('Frage q1?', { selector: ':not(.sr-only)' })).toBeVisible();
    fireEvent.keyDown(elsewhere, { key: '1', code: 'Digit1' });
    fireEvent.click(screen.getByTitle(de('agentQuestionExpand')));
    expect(option(/q1 Option 1/)).toHaveAttribute('aria-pressed', 'false');
  });

  it('a single choice moves on after 200 ms and keeps the focus on the options', () => {
    render(<Harness questions={[question('q1'), question('q2'), question('q3')]} onAnswer={onAnswer} onSkip={onSkip} />);
    expect(screen.getByText('1/3')).toBeInTheDocument();
    option(/q1 Option 1/).focus();
    fireEvent.click(option(/q1 Option 1/));
    expect(screen.getByText('1/3')).toBeInTheDocument();
    act(() => vi.advanceTimersByTime(200));
    expect(screen.getByText('2/3')).toBeInTheDocument();
    expect(document.activeElement).toBe(option(/q2 Option 1/));
    // From elsewhere the focus stays where it was.
    const elsewhere = screen.getByRole('button', { name: 'Woanders' });
    elsewhere.focus();
    fireEvent.keyDown(elsewhere, { key: '1', code: 'Digit1' });
    act(() => vi.advanceTimersByTime(200));
    expect(screen.getByText('3/3')).toBeInTheDocument();
    expect(document.activeElement).toBe(elsewhere);
  });

  it('the field is the active question\'s own answer, kept per question; back and send', async () => {
    render(<Harness questions={[question('q1'), question('q2', true)]} onAnswer={onAnswer} onSkip={onSkip} />);
    const next = () => screen.getByRole('button', { name: de('agentQuestionNext') });
    expect(next()).toBeDisabled();
    fireEvent.change(field(), { target: { value: 'seit 1607' } });
    expect(next()).toBeEnabled();
    await act(async () => fireEvent.click(next()));
    expect(field()).toHaveValue('');
    fireEvent.click(option(/q2 Option 2/));
    fireEvent.click(screen.getByRole('button', { name: de('agentQuestionPrevious') }));
    expect(field()).toHaveValue('seit 1607');
    await act(async () => fireEvent.submit(field().form!));
    expect(screen.getByText('2/2')).toBeInTheDocument();
    expect(onAnswer).not.toHaveBeenCalled();
    await act(async () => fireEvent.click(screen.getByRole('button', { name: de('agentQuestionSubmitAll') })));
    expect(onAnswer).toHaveBeenCalledWith({ q1: 'seit 1607', q2: ['q2 Option 2'] });
  });

  it('an option sets typed text aside into the chat draft', () => {
    render(<Harness questions={[question('q1', true)]} onAnswer={onAnswer} onSkip={onSkip} />);
    fireEvent.change(field(), { target: { value: 'eigene Antwort' } });
    fireEvent.click(option(/q1 Option 1/));
    expect(field()).toHaveValue('');
    expect(info).toHaveBeenCalledOnce();
    expect(readQuestionState('pause').answers.q1).toEqual({ custom: '', selected: ['q1 Option 1'] });
  });

  it('typing within 200 ms of a pick cancels the move on and sends nothing for it', () => {
    render(<Harness questions={[question('q1')]} onAnswer={onAnswer} onSkip={onSkip} />);
    fireEvent.click(option(/q1 Option 1/));
    fireEvent.change(field(), { target: { value: 'hal' } });
    act(() => vi.advanceTimersByTime(200));
    expect(onAnswer).not.toHaveBeenCalled();
  });

  it('a key from an IME composition picks nothing', () => {
    render(<Harness questions={[question('q1', true)]} onAnswer={onAnswer} onSkip={onSkip} />);
    fireEvent.keyDown(field(), { key: 'Process', code: 'Digit1', altKey: true, keyCode: 229 });
    expect(option(/q1 Option 1/)).toHaveAttribute('aria-pressed', 'false');
  });

  it('the answer field leaves the chat draft\'s files alone', () => {
    render(<Harness questions={[question('q1')]} onAnswer={onAnswer} onSkip={onSkip} />);
    expect(fireEvent.keyDown(field(), { key: 'Backspace' })).toBe(false);
    const file = new File(['x'], 'a.png', { type: 'image/png' });
    expect(fireEvent.paste(field(), { clipboardData: { items: [{ kind: 'file', getAsFile: () => file }] } })).toBe(false);
    fireEvent.change(field(), { target: { value: 'a' } });
    expect(fireEvent.keyDown(field(), { key: 'Backspace' })).toBe(true);
  });

  it('the answer field is described by the active question, which is announced as it changes', async () => {
    render(<Harness questions={[question('q1'), question('q2')]} onAnswer={onAnswer} onSkip={onSkip} />);
    const described = () => document.getElementById(field().getAttribute('aria-describedby')!);
    expect(described()).toHaveTextContent('1/2: Frage q1?');
    expect(described()).toHaveAttribute('aria-live', 'polite');
    fireEvent.change(field(), { target: { value: 'eigene' } });
    await act(async () => fireEvent.submit(field().form!));
    expect(described()).toHaveTextContent('2/2: Frage q2?');
  });

  it('dismiss skips', () => {
    render(<Harness questions={[question('q1')]} onAnswer={onAnswer} onSkip={onSkip} />);
    fireEvent.click(screen.getByRole('button', { name: de('agentQuestionSkip') }));
    expect(onSkip).toHaveBeenCalledOnce();
  });
});
