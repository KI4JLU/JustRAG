import { useLayoutEffect, useRef } from 'react';
import { Copy, Info } from 'lucide-react';
import { BreadcrumbBack, Button, Alert, AlertDescription } from '@ki4jlu/design-system';
import { useTheme } from '../../../contexts/ThemeContext';
import { RoleEditorBody } from './RoleEditorBody';
import { editTarget, type RoleEditor } from './roleEditor';
import type { RoleView } from './roleModel';
import { useAssistantSettings } from './useAssistantSettings';

/**
 * „Neue Rolle" / „Als eigene Rolle kopieren" / „Bearbeiten": replaces the
 * Verhalten content (not a modal) with the role editor (RoleEditorBody, the
 * same one „Vorlagen" edits a role template with) — name and description,
 * how a chat in the role starts, the role prompt with AI help and the role's
 * own rules. A template's prompt and rules
 * are the system preset: shown, not editable (its start is). The dialog
 * footer switches to this view's own actions while it is open
 * (BehaviorSection renders them).
 */
export function RoleEditorView({
    kbId, editor, setEditor, onBack, onCopyTemplate, cover, onStartPage, ragPrompt, dynamicSample, sampleLoading, onNewExample,
}: {
    kbId: string;
    editor: RoleEditor;
    setEditor: (e: RoleEditor) => void;
    onBack: () => void;
    /** A template: start an own copy of it instead. */
    onCopyTemplate?: () => void;
    /** The role's cover band (a template's own). */
    cover: Pick<RoleView, 'cover'>;
    /** The role has a card on the start page. */
    onStartPage: boolean;
    ragPrompt: string | null;
    dynamicSample: string[];
    sampleLoading: boolean;
    onNewExample: () => void;
}) {
    const { t } = useTheme();
    const { draft, catalog } = useAssistantSettings();
    const rootRef = useRef<HTMLDivElement>(null);
    // The view replaces the role list in place: it opens at its top, not at the list's scroll position.
    useLayoutEffect(() => {
        rootRef.current?.scrollIntoView?.({ block: 'start' });
    }, []);
    const editing = editTarget(editor);
    const template = editor.kind === 'template';
    const copyOf = editor.kind === 'new' ? editor.copyOf : undefined;

    const title = template ? t('asstEditorTemplateTitle').replace('{name}', editor.name)
        : editing ? t('asstEditorEditTitle')
            : copyOf ? t('asstEditorCopyTitle') : t('asstNewRole');
    const hint = template ? t('asstEditorTemplateHint')
        : editing ? t('asstEditorEditHint')
            : copyOf ? t('asstEditorCopyHint').replace('{name}', copyOf) : t('asstEditorNewHint');

    return (
        <div ref={rootRef} className="flex scroll-mt-6 flex-col gap-6 pt-2">
            <div className="flex flex-col gap-1">
                <BreadcrumbBack trail={[t('kbSettingsTabBehavior'), t('asstTabRole')]} onClick={onBack} />
                <h3 className="m-0 text-2xl font-semibold text-on-surface">{title}</h3>
                <p className="m-0 mt-1 text-sm text-on-surface-variant">{hint}</p>
            </div>

            {template && onCopyTemplate && (
                <Alert icon={<Info />}><AlertDescription>
                    <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
                        {t('asstTemplateFixedNotice')}
                        <Button variant="link" size="sm" className="h-auto p-0" onClick={onCopyTemplate}>
                            <Copy className="size-4" aria-hidden="true" /> {t('asstCopyTemplate')}
                        </Button>
                    </span>
                </AlertDescription></Alert>
            )}

            {catalog && (
                <RoleEditorBody
                    kbId={kbId}
                    topic={draft?.title ?? ''}
                    catalog={catalog}
                    editor={editor}
                    setEditor={setEditor}
                    fixed={template}
                    label={title}
                    cover={cover}
                    startTitle={t('asstRoleStartTitle')}
                    startSub={t('asstRoleStartSub')}
                    startNote={onStartPage && <p className="m-0 text-xs text-on-surface-variant">{t('asstRoleStartOnPage')}</p>}
                    ragPrompt={ragPrompt}
                    dynamicSample={dynamicSample}
                    sampleLoading={sampleLoading}
                    onNewExample={onNewExample}
                />
            )}
        </div>
    );
}
