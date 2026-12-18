import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useRef, type ReactNode } from 'react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { PromptInput, PromptInputActionMenu, PromptInputActionMenuContent, PromptInputActionMenuTrigger, PromptInputAttachments } from '@ki4jlu/design-system';
import { createComposerDraft, type ComposerDraft } from '../../hooks/composerDraft';
import { chipCommand, matchSkills, slashQuery, splitSkill, type AgentSkill } from '../../hooks/useAgentSkills';
import { AgentSkillMenu, SkillMenuTextarea } from './AgentSkillMenu';
import { useSkillPicker } from '../../hooks/useSkillPicker';

const authFetch = vi.hoisted(() => vi.fn());
vi.mock('../../api', () => ({ API_BASE_URL: '', authFetch }));
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ language: 'de', t: (key: string) => key }) }));

// jsdom has no scrollIntoView; cmdk keeps the highlighted option in view with it.
beforeAll(() => { Element.prototype.scrollIntoView = () => {}; });

const skill = (command: string, description: string, plugin?: [string, string]): AgentSkill =>
  ({ command, name: command, description, plugin_id: plugin?.[0] ?? 'atlas', plugin_name: plugin?.[1] ?? 'Atlas', platform: !plugin });

function Composer({ draft, children }: { draft: ComposerDraft; children?: ReactNode }) {
  const ref = useRef<HTMLTextAreaElement>(null);
  const picker = useSkillPicker('atlas', draft, false, ref);
  return (
    <AgentSkillMenu picker={picker}>
      <PromptInput onSubmit={() => {}}>
        <PromptInputAttachments leading={picker.chipNode}>{() => null}</PromptInputAttachments>
        <PromptInputActionMenu>
          <PromptInputActionMenuTrigger aria-label="Hinzufügen" />
          <PromptInputActionMenuContent>{picker.menuItem}</PromptInputActionMenuContent>
        </PromptInputActionMenu>
        <SkillMenuTextarea ref={ref} draft={draft} picker={picker} aria-label="Nachricht" />
        {children}
      </PromptInput>
    </AgentSkillMenu>
  );
}

function renderMenu(skills: AgentSkill[], initial = '') {
  authFetch.mockReset();
  authFetch.mockImplementation(async () => new Response(JSON.stringify(skills)));
  const draft = createComposerDraft();
  draft.set(initial);
  render(<Composer draft={draft} />);
  const field = screen.getByRole('textbox', { name: 'Nachricht' }) as HTMLTextAreaElement;
  const type = (text: string) => act(() => { fireEvent.change(field, { target: { value: text } }); });
  return { draft, field, type };
}

describe('draft helpers', () => {
  // Oracle: the picker is for the first word while it is typed; a chosen skill is `/<command> ` up front.
  it('reads the slash word and the chosen skill', () => {
    expect(slashQuery('/')).toBe('');
    expect(slashQuery('/deep')).toBe('deep');
    expect(slashQuery('/deep-research ')).toBeNull();
    expect(slashQuery('hallo /deep')).toBeNull();
    expect(chipCommand('/deep-research Frage')).toBe('deep-research');
    expect(chipCommand('/deep-research')).toBeNull();
    expect(splitSkill('/pdf Frage', 'pdf')).toEqual({ prefix: '/pdf ', rest: 'Frage' });
    expect(splitSkill('/pdf Frage', null)).toEqual({ prefix: '', rest: '/pdf Frage' });
  });
  it('matches command and description, case-insensitively', () => {
    const skills = [skill('pdf', 'PDFs lesen'), skill('fristen', 'Termine aus Ordnungen')];
    expect(matchSkills(skills, 'PD').map(s => s.command)).toEqual(['pdf']);
    expect(matchSkills(skills, 'ordnung').map(s => s.command)).toEqual(['fristen']);
  });
});

describe('AgentSkillMenu', () => {
  it('groups by source, filters, and turns the pick into a chip the draft carries', async () => {
    const { draft, field, type } = renderMenu([skill('deep-research', 'Recherche'), skill('fristen', 'Termine', ['p1', 'Studienbüro'])]);
    expect(screen.queryByRole('listbox')).toBeNull();
    type('/');
    const list = await screen.findByRole('listbox', { name: 'agentSkills' });
    expect(within(list).getAllByRole('option')).toHaveLength(2);
    expect(within(list).getByText('agentSkillsPlatform')).toBeInTheDocument();
    expect(within(list).getByText('agentSkillsPlugin')).toBeInTheDocument();
    type('/fri');
    await waitFor(() => expect(within(list).getAllByRole('option')).toHaveLength(1));
    act(() => { fireEvent.keyDown(field, { key: 'Enter' }); });
    expect(draft.get()).toBe('/fristen ');
    await waitFor(() => expect(screen.queryByRole('listbox')).toBeNull());
    expect(field.value).toBe('');
    expect(screen.getByText('fristen')).toBeVisible();
    type('Wann?');
    expect(draft.get()).toBe('/fristen Wann?');
  });

  it('shows a draft that starts with a known skill as its chip, and Backspace at the start removes it', async () => {
    const { draft, field } = renderMenu([skill('pdf', 'PDFs')], '/pdf Frage');
    await screen.findByRole('button', { name: 'agentSkillRemove' });
    expect(field.value).toBe('Frage');
    field.setSelectionRange(0, 0);
    act(() => { fireEvent.keyDown(field, { key: 'Backspace' }); });
    expect(draft.get()).toBe('Frage');
    expect(screen.queryByRole('button', { name: 'agentSkillRemove' })).toBeNull();
  });

  it('leaves an unknown /word as text', async () => {
    const { field } = renderMenu([skill('pdf', 'PDFs')], '/etc/hosts lesen');
    await waitFor(() => expect(authFetch).toHaveBeenCalled());
    expect(field.value).toBe('/etc/hosts lesen');
    expect(screen.queryByRole('button', { name: 'agentSkillRemove' })).toBeNull();
  });

  it('opens from „+" › Skills over text already typed, and keeps it', async () => {
    const { draft, type } = renderMenu([skill('pdf', 'PDFs')]);
    type('Fasse zusammen');
    fireEvent.pointerDown(screen.getByRole('button', { name: 'Hinzufügen' }), { button: 0, ctrlKey: false });
    fireEvent.click(await screen.findByRole('menuitem', { name: /agentSkills/ }));
    fireEvent.click(await screen.findByRole('option'));
    expect(draft.get()).toBe('/pdf Fasse zusammen');
  });

  it('keeps the body when „+" › Skills replaces a chip, even one starting with a slash', async () => {
    const { draft } = renderMenu([skill('pdf', 'PDFs'), skill('xlsx', 'Tabellen')], '/pdf /etc/hosts lesen');
    await screen.findByRole('button', { name: 'agentSkillRemove' });
    fireEvent.pointerDown(screen.getByRole('button', { name: 'Hinzufügen' }), { button: 0, ctrlKey: false });
    fireEvent.click(await screen.findByRole('menuitem', { name: /agentSkills/ }));
    fireEvent.click((await screen.findAllByRole('option'))[1]);
    expect(draft.get()).toBe('/xlsx /etc/hosts lesen');
  });

  it('reads the list again at each open, keeping the last one meanwhile', async () => {
    const { type } = renderMenu([skill('pdf', 'PDFs')]);
    type('/');
    await screen.findByRole('option');
    type('');
    authFetch.mockImplementation(async () => new Response(JSON.stringify([skill('pdf', 'PDFs'), skill('xlsx', 'Tabellen')])));
    type('/');
    expect(screen.getAllByRole('option')).toHaveLength(1);
    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(2));
    expect(authFetch).toHaveBeenCalledTimes(2);
  });

  it('does not send a half-typed command while the list is read', async () => {
    authFetch.mockReset();
    let answer: (r: Response) => void = () => {};
    authFetch.mockImplementation(() => new Promise<Response>(resolve => { answer = resolve; }));
    const draft = createComposerDraft();
    render(<Composer draft={draft} />);
    const field = screen.getByRole('textbox', { name: 'Nachricht' });
    act(() => { fireEvent.change(field, { target: { value: '/p' } }); });
    const enter = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true });
    act(() => { field.dispatchEvent(enter); });
    expect(enter.defaultPrevented).toBe(true);
    await act(async () => { answer(new Response(JSON.stringify([skill('pdf', 'PDFs')]))); });
    expect(await screen.findByRole('option')).toBeVisible();
  });

  it('starts a fresh read when the list reopens while one is still out', async () => {
    authFetch.mockReset();
    const answers: ((r: Response) => void)[] = [];
    authFetch.mockImplementation(() => new Promise<Response>(resolve => { answers.push(resolve); }));
    const draft = createComposerDraft();
    render(<Composer draft={draft} />);
    const field = screen.getByRole('textbox', { name: 'Nachricht' });
    const type = (text: string) => act(() => { fireEvent.change(field, { target: { value: text } }); });
    type('/');
    type('');
    type('/');
    await waitFor(() => expect(authFetch).toHaveBeenCalledTimes(2));
    await act(async () => { answers[0](new Response(JSON.stringify([skill('alt', 'Alt')]))); });
    expect(screen.queryByRole('option')).toBeNull();
    await act(async () => { answers[1](new Response(JSON.stringify([skill('pdf', 'PDFs')]))); });
    expect(await screen.findByRole('option', { name: /pdf/ })).toBeVisible();
  });

  it('leaves the chip alone while text is composed (IME)', async () => {
    const { draft, field } = renderMenu([skill('pdf', 'PDFs')], '/pdf ');
    await screen.findByRole('button', { name: 'agentSkillRemove' });
    field.setSelectionRange(0, 0);
    act(() => { fireEvent.keyDown(field, { key: 'Backspace', keyCode: 229 }); });
    expect(draft.get()).toBe('/pdf ');
  });

  it('stays closed after Escape until the slash word is gone', async () => {
    const { type, field } = renderMenu([skill('pdf', 'PDFs')]);
    type('/p');
    await screen.findByRole('option');
    act(() => { fireEvent.keyDown(field, { key: 'Escape' }); });
    await waitFor(() => expect(screen.queryByRole('listbox')).toBeNull());
    type('/pd');
    expect(screen.queryByRole('listbox')).toBeNull();
    type('');
    type('/');
    expect(await screen.findByRole('option')).toBeVisible();
  });

  it('reads again after a failure only when the list opens again', async () => {
    const { type } = renderMenu([skill('pdf', 'PDFs')]);
    authFetch.mockImplementationOnce(async () => new Response('', { status: 500 }));
    type('/');
    expect(await screen.findByText('agentSkillsFailed')).toBeVisible();
    type('/p');
    expect(authFetch).toHaveBeenCalledTimes(1);
    type('');
    type('/');
    expect(await screen.findByRole('option')).toBeVisible();
    expect(authFetch).toHaveBeenCalledTimes(2);
  });

  it('says when nothing matches', async () => {
    const { type } = renderMenu([skill('pdf', 'PDFs')]);
    type('/mensa');
    expect(await screen.findByText('agentSkillsNoMatch')).toBeVisible();
  });

  // A long catalog: every skill is listed, a query narrows it, the read happens once.
  it('lists and filters 300 skills across plugins', async () => {
    const skills = Array.from({ length: 300 }, (_, i) => skill(`skill-${i}`, `Beschreibung ${i}`, [`p${i % 5}`, `Plugin ${i % 5}`]));
    const { type } = renderMenu(skills);
    type('/');
    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(300));
    type('/skill-29');
    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(11));
    expect(authFetch).toHaveBeenCalledTimes(1);
  });
});
