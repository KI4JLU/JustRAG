import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { AxiosError, type AxiosResponse } from 'axios';
import { LanguageMenu } from './LanguageMenu';
import { TranslationOutput } from './TranslationOutput';

vi.mock('../../hooks/useReducedMotion', () => ({ useReducedMotion: () => false, getMotionProps: () => ({}) }));
const themeMock = { t: (k: string) => k, language: 'en' as const };
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => themeMock }));

beforeEach(() => {
  vi.clearAllMocks();
  Element.prototype.scrollIntoView = vi.fn();
  Element.prototype.hasPointerCapture = vi.fn(() => false);
  Element.prototype.setPointerCapture = vi.fn();
  Element.prototype.releasePointerCapture = vi.fn();
});

describe('LanguageMenu', () => {
  it('names the chosen language in its button and lists the languages in the contract’s order', async () => {
    render(<LanguageMenu label="Zielsprache" value="de" onChange={vi.fn()} />);
    const trigger = screen.getByRole('button', { name: 'Zielsprache: translatorLang_de' });
    await userEvent.click(trigger);
    const items = await screen.findAllByRole('menuitemradio');
    expect(items.map((i) => i.textContent)).toEqual([
      'translatorLang_en_gb',
      'translatorLang_en_us',
      'translatorLang_de',
      'translatorLang_uk',
      'translatorLang_fr',
      'translatorLang_es',
      'translatorLang_it',
      'translatorLang_nl',
      'translatorLang_pl',
      'translatorLang_pt',
      'translatorLang_ru',
      'translatorLang_zh',
      'translatorLang_ja',
    ]);
    expect(items.filter((i) => i.getAttribute('aria-checked') === 'true').map((i) => i.textContent)).toEqual([
      'translatorLang_de',
    ]);
  });

  it('offers „Automatisch“ first for a source and reports the choice', async () => {
    const onChange = vi.fn();
    render(<LanguageMenu label="Ausgangssprache" allowAuto value="auto" onChange={onChange} />);
    await userEvent.click(screen.getByRole('button', { name: 'Ausgangssprache: translatorDetectLanguage' }));
    const items = await screen.findAllByRole('menuitemradio');
    expect(items[0]).toHaveTextContent('translatorDetectLanguage');
    // auto, en-gb, en-us, de, uk, fr: the sixth entry.
    await userEvent.click(items[5]);
    expect(onChange).toHaveBeenCalledWith('fr');
  });

  it('has no automatic entry for a target', async () => {
    render(<LanguageMenu label="Zielsprache" value="en-gb" onChange={vi.fn()} />);
    await userEvent.click(screen.getByRole('button', { name: /Zielsprache/ }));
    expect(await screen.findAllByRole('menuitemradio')).toHaveLength(13);
  });
});

describe('TranslationOutput', () => {
  const refused = new AxiosError('x', 'ERR_BAD_RESPONSE', undefined, undefined, {
    status: 502,
    data: { error: 'english', code: 'translator_model_failed' },
  } as AxiosResponse);

  const out = () => document.querySelector('output') as HTMLElement;

  it('shows the text, an empty note, a spinner while pending, and a failure in the shared words', () => {
    const { rerender } = render(<TranslationOutput htmlFor="x" pending={false} error={null} text="Hello" />);
    expect(out()).toHaveTextContent('Hello');
    rerender(<TranslationOutput htmlFor="x" pending={false} error={null} text={undefined} />);
    expect(out()).toHaveTextContent('translatorEmpty');
    rerender(<TranslationOutput htmlFor="x" pending error={null} text={undefined} />);
    expect(out()).toHaveAttribute('aria-busy', 'true');
    rerender(<TranslationOutput htmlFor="x" pending={false} error={refused} text="old" />);
    expect(out()).toHaveTextContent('errorTranslatorModelFailed');
    expect(out()).not.toHaveTextContent('old');
  });
});
