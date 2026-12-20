import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { Check, Info, Sparkles } from 'lucide-react';
import { Button, Input, Shimmer, Alert, AlertDescription } from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { DEFAULT_NAMES } from '../../../utils/systemNames';
import {
    defaultStart, describeRole, generateRolePrompt, NotAvailableError, reviseRolePrompt, type BehaviorCatalog, type EntryStart, type RuleSet,
} from './api';
import { RoleStartEditor } from './ChatStartEditor';
import { RoleNameFields, RolePromptField } from './RoleFields';
import { RolePanelFrame } from './RolePreviewPanel';
import { IconTile } from './roles';
import { ROLE_DESC_MAX, idleAi, type PromptAi } from './roleEditor';
import type { RoleView } from './roleModel';
import { SystemPromptPanel } from './SystemPromptPanel';

const SUGGESTION_KEYS = ['asstGenExample1', 'asstGenExample2', 'asstGenExample3', 'asstGenExample4', 'asstGenExample5'];

/** What the role editor edits: a topic's role (RoleEditor) and a role template („Vorlagen") alike. */
export interface RoleDraft {
    name: string;
    description: string;
    prompt: string;
    rules: RuleSet;
    /** How a chat in the role starts; undefined = the input field. */
    start?: EntryStart;
    ai: PromptAi;
}

/**
 * Applies a change to the editor as it is when the change lands, not as it
 * was when it started: an AI answer arrives after the person may have
 * switched a rule or edited the start, and must not undo that — nor may two
 * answers landing before the next render (revision and description) undo
 * each other, so each change is chained onto the one before it. Once the
 * editor is gone (cancelled, another role opened), late answers are dropped.
 */
function useLiveUpdate<T>(editor: T, setEditor: (e: T) => void) {
    const live = useRef({ editor, setEditor });
    const alive = useRef(true);
    useLayoutEffect(() => {
        live.current = { editor, setEditor };
    });
    useEffect(() => {
        alive.current = true;
        return () => { alive.current = false; };
    }, []);
    return useCallback((fn: (e: T) => T) => {
        if (!alive.current) return;
        const next = fn(live.current.editor);
        live.current = { ...live.current, editor: next };
        live.current.setEditor(next);
    }, []);
}

/**
 * The role prompt in the edit screen: the AI help above it — generate a
 * prompt from a description while there is none, revise the one there is by
 * an instruction — then the prompt itself.
 */
function PromptEditor<T extends RoleDraft>({ kbId, topic, language, names, editor, setEditor, update, maxPrompt }: {
    kbId: string | null;
    /** The KB's name: context for the generated role ('' for a template). */
    topic: string;
    /** The language the role prompt is written in. */
    language: string;
    names: BehaviorCatalog['names'];
    editor: T;
    setEditor: (e: T) => void;
    /** The editor's one live update (useLiveUpdate), shared with the description's AI help. */
    update: (fn: (e: T) => T) => void;
    maxPrompt: number;
}) {
    const { t } = useTheme();
    const promptRef = useRef<HTMLTextAreaElement>(null);
    const empty = !editor.prompt.trim();
    const { ai } = editor;

    const run = async (query: string) => {
        const q = query.trim();
        if (!q) return;
        // The prompt is locked while the AI works; everything else stays editable.
        const before = editor.prompt;
        update(e => ({ ...e, ai: { query, phase: 'busy' } }));
        try {
            if (empty) {
                const res = await generateRolePrompt(kbId, q, topic, language);
                // A new role takes the suggested name; an edited one keeps its own.
                update(e => ({ ...e, name: e.name.trim() ? e.name : res.name, prompt: res.prompt, ai: idleAi }));
            } else {
                const res = await reviseRolePrompt(kbId, before, q, language);
                update(e => ({ ...e, prompt: res.prompt, ai: { ...idleAi, undo: before } }));
            }
        } catch (err) {
            update(e => ({ ...e, ai: { query, phase: err instanceof NotAvailableError ? 'unavailable' : 'error' } }));
        }
    };

    return (
        <div className="mt-2 flex flex-col gap-3">
            <form
                className="flex flex-col gap-2 sm:flex-row"
                onSubmit={(e) => {
                    e.preventDefault();
                    void run(ai.query);
                }}
            >
                <Input
                    aria-label={empty ? t('asstGenLabel') : t('asstReviseLabel')}
                    value={ai.query}
                    disabled={ai.phase === 'busy'}
                    onChange={(e) => setEditor({ ...editor, ai: { ...ai, query: e.target.value } })}
                    placeholder={empty ? t('asstGenPlaceholder') : t('asstRevisePlaceholder')}
                    className="flex-1"
                />
                <Button type="submit" variant="outline" disabled={!ai.query.trim() || ai.phase === 'busy'}>
                    <Sparkles className="size-4" aria-hidden="true" /> {empty ? t('asstGenerate') : t('asstRevise')}
                </Button>
            </form>
            {empty && ai.phase !== 'busy' && (
                <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm text-on-surface-variant">{t('asstExamples')}</span>
                    {SUGGESTION_KEYS.map((k) => (
                        <Button key={k} variant="outline" size="sm" className="rounded-full" onClick={() => void run(t(k))}>
                            {t(k)}
                        </Button>
                    ))}
                </div>
            )}
            {ai.phase === 'busy' && (
                <div className="flex items-center gap-3 rounded-xl bg-surface-container px-4 py-3">
                    <IconTile icon="sparkles" size="sm" />
                    <Shimmer className="m-0 text-sm">{(empty ? t('asstGenBusy') : t('asstReviseBusy')).replace('{q}', ai.query.trim())}</Shimmer>
                </div>
            )}
            {ai.undo !== undefined && (
                <Alert tone="info" icon={<Check />}><AlertDescription>
                    {t('asstRevised')}{' '}
                    <Button variant="link" size="sm" className="h-auto p-0 align-baseline" onClick={() => setEditor({ ...editor, prompt: ai.undo ?? editor.prompt, ai: idleAi })}>
                        {t('asstUndo')}
                    </Button>
                </AlertDescription></Alert>
            )}
            {(ai.phase === 'unavailable' || ai.phase === 'error') && (
                <Alert tone="warning" icon={<Info />}><AlertDescription>
                    {ai.phase === 'unavailable' ? t('asstGenUnavailable') : empty ? t('asstGenFailed') : t('asstReviseFailed')}
                </AlertDescription></Alert>
            )}
            <RolePromptField
                textareaRef={promptRef}
                value={editor.prompt}
                max={maxPrompt}
                disabled={ai.phase === 'busy'}
                // Not while the AI writes the prompt: its answer would replace the skeleton.
                onInsertSkeleton={ai.phase === 'busy' ? undefined : () => {
                    setEditor({ ...editor, prompt: t('asstPromptSkeleton') });
                    requestAnimationFrame(() => promptRef.current?.focus());
                }}
                onChange={(prompt) => setEditor({ ...editor, prompt, ai: { ...ai, undo: undefined } })}
                names={names}
            />
        </div>
    );
}

/**
 * The role editor's body — the one layout a topic's role editor (Verhalten)
 * and a role template's („Vorlagen") both render, so every field and option
 * is the same in both: name and description with the AI description, how a
 * chat in the role starts, and the system prompt with the role prompt (and
 * its AI help) and the role's rules. `fixed` shows a template inside a topic:
 * its name, prompt and rules read only (its start stays editable). `leftExtra`
 * goes below the name fields (a template's colour and switches); the screen
 * around it — header, footer actions — is the caller's.
 */
export function RoleEditorBody<T extends RoleDraft>({
    kbId, topic, catalog, editor, setEditor, fixed = false, label, cover, leftExtra,
    startTitle, startSub, startNote, ragPrompt, dynamicSample, sampleLoading, onNewExample, onDescribingChange,
}: {
    /** The topic whose role this is; null = a role template (the AI help runs without a topic). */
    kbId: string | null;
    /** The topic's name: context for a generated role ('' for a template). */
    topic: string;
    /** In the language the role is written in: its rules, limits and placeholder names. */
    catalog: BehaviorCatalog;
    editor: T;
    setEditor: (e: T) => void;
    fixed?: boolean;
    /** The frame's accessible name. */
    label: string;
    /** The role's cover band (its colour). */
    cover: Pick<RoleView, 'cover'>;
    leftExtra?: React.ReactNode;
    startTitle: string;
    startSub: string;
    startNote?: React.ReactNode;
    ragPrompt: string | null;
    dynamicSample?: string[];
    sampleLoading?: boolean;
    onNewExample?: () => void;
    /** The AI writes the description (a caller that saves on its own holds the save until it lands). */
    onDescribingChange?: (busy: boolean) => void;
}) {
    const { t } = useTheme();
    const [describing, setDescribing] = useState<'idle' | 'busy' | 'error'>('idle');
    const update = useLiveUpdate(editor, setEditor);
    // The description from the role's name and prompt, in the language the role is written in.
    const describe = async () => {
        setDescribing('busy');
        onDescribingChange?.(true);
        try {
            const res = await describeRole(kbId, editor.name.trim(), editor.prompt, catalog.language);
            update(e => ({ ...e, description: res.description.slice(0, ROLE_DESC_MAX) }));
            setDescribing('idle');
        } catch {
            setDescribing('error');
        } finally {
            onDescribingChange?.(false);
        }
    };
    const start = editor.start ?? defaultStart();
    const names = catalog.names ?? DEFAULT_NAMES;

    return (
        <RolePanelFrame
            label={label}
            role={cover}
            start={start}
            left={(
                <div className="flex flex-col gap-4 px-6">
                    {fixed ? (
                        <div>
                            <h4 className="m-0 text-xl font-semibold leading-snug text-on-surface">{editor.name}</h4>
                            {editor.description && <p className="m-0 mt-1 text-sm leading-6 text-on-surface-variant">{editor.description}</p>}
                        </div>
                    ) : (
                        <RoleNameFields
                            name={editor.name}
                            description={editor.description}
                            onName={(name) => setEditor({ ...editor, name })}
                            onDescription={(description) => setEditor({ ...editor, description })}
                            nameMax={catalog.limits.roleNameMax}
                            descriptionMax={ROLE_DESC_MAX}
                            describe={{
                                busy: describing === 'busy',
                                failed: describing === 'error',
                                canRun: !!editor.prompt.trim(),
                                run: () => void describe(),
                            }}
                        />
                    )}
                    {leftExtra}
                </div>
            )}
            stage={(
                // The start is edited right here; the chat image is the preview's (Verhalten), not the edit screen's.
                <div className="flex flex-col gap-4 px-6 py-5">
                    <div className="flex flex-col">
                        <span className="text-base font-semibold text-on-surface">{startTitle}</span>
                        <span className="text-sm text-on-surface-variant">{startSub}</span>
                    </div>
                    <RoleStartEditor
                        start={start}
                        onChange={(fn) => setEditor({ ...editor, start: fn(editor.start ?? defaultStart()) })}
                        roleName={editor.name.trim() || t('asstAssistant')}
                        dynamicSample={dynamicSample}
                        sampleLoading={sampleLoading}
                        onNewExample={onNewExample}
                    />
                    {startNote}
                </div>
            )}
            right={(
                <SystemPromptPanel
                    catalog={catalog}
                    prompt={editor.prompt}
                    template={fixed}
                    rules={editor.rules}
                    onRulesChange={fixed ? undefined : (fn) => setEditor({ ...editor, rules: fn(editor.rules) })}
                    promptEditor={fixed ? undefined : (
                        <PromptEditor
                            kbId={kbId}
                            topic={topic}
                            language={catalog.language}
                            names={names}
                            editor={editor}
                            setEditor={setEditor}
                            update={update}
                            maxPrompt={catalog.limits.promptMax}
                        />
                    )}
                    ragPrompt={ragPrompt}
                />
            )}
        />
    );
}
