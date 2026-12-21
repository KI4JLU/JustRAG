import { memo, useCallback, useId, useMemo, useRef, useState } from 'react';
import axios from 'axios';
import { RefreshCw, Upload } from 'lucide-react';
import { Alert, Badge, Button, PanelSection, SettingsRow, Skeleton, Stack, Switch } from '@ki4jlu/design-system';
import { useAdminAgentSettings, type PluginForm } from '../../../contexts/AdminAgentSettingsContext';
import { useTheme } from '../../../contexts/ThemeContext';
import { useModalContext } from '../../../contexts/ModalContext';
import { adminPluginsUrl, connectorKey, usePluginRead, type ConnectorEdit, usePluginRowCount, type PluginDetail, type ConnectorSetting } from '../../../hooks/useAgentPlugins';
import { errorInfo, type ErrorInfo, userErrorMessage } from '../../../utils/userErrors';
import { SelectFieldRow } from '../../form/SettingsFieldRow';
import { FooterActions } from '../FooterActions';
import { PluginHeader, PluginStateBadge, type PluginPageProps } from './PluginCatalog';
import { useRepositoryCredential } from '../../../hooks/useRepositoryCredential';
import { PluginSourceFields, PluginSyncStatus } from './PluginSourceFields';
import { PluginWebhook } from './PluginWebhook';
import { PluginSnapshotView } from './PluginSnapshotView';
import { PluginZipDropzone } from './PluginUpload';
import { usePluginZipUpload } from '../../../hooks/usePluginZipUpload';

interface EditorProps extends PluginPageProps {
    form: Extract<PluginForm, { kind: 'edit' }>;
}

export function PluginEditor(props: EditorProps) {
    const { t } = useTheme();
    const { pluginBusy, setPluginBusy } = useAdminAgentSettings();
    const [syncError, setSyncError] = useState<ErrorInfo | null>(null);
    const url = adminPluginsUrl + '/' + encodeURIComponent(props.form.item.id);
    const { data, error, reload } = usePluginRead<PluginDetail>(url);
    async function sync() {
        setPluginBusy(true);
        setSyncError(null);
        try {
            await axios.post(url + '/sync');
        } catch (failure) {
            setSyncError(errorInfo(failure));
        } finally {
            // A failed manual sync also updates the persisted timestamp, result and error.
            reload();
            setPluginBusy(false);
        }
    }
    if (data) return <Editor {...props} detail={data} url={url} onSync={sync} syncError={syncError} />;
    return <Stack>
        <PluginHeader title={props.form.item.name} busy={pluginBusy} onBack={props.onBack} />
        {error ? <Alert tone="error">{userErrorMessage(error, t)}</Alert> : <Skeleton aria-label={t('loading')} className="h-20" />}
        <FooterActions slot={props.footerSlot}>
            <Button variant="outline" disabled={pluginBusy} onClick={props.onBack}>{t('done')}</Button>
            {error != null && <Button onClick={reload}>{t('refresh')}</Button>}
        </FooterActions>
    </Stack>;
}

const RevisionRow = memo(function RevisionRow({ revision, live, newest, blocked, liveLabel, onActivate }: {
    revision: PluginDetail['revisions'][number]; live: boolean; newest: boolean; blocked: boolean; liveLabel: string; onActivate: (commit: string) => void;
}) {
    const { t, language } = useTheme();
    return <SettingsRow label={<code className="break-all">{revision.commit}</code>}
        description={<time dateTime={revision.fetched_at}>{new Date(revision.fetched_at).toLocaleString(language)}</time>}>
        <Stack align="start">{live ? <Badge>{t(liveLabel)}</Badge> : newest ? <Badge>{t('pluginDraft')}</Badge>
            : <Button variant="outline" disabled={blocked} onClick={() => onActivate(revision.commit)}><span className="whitespace-normal">{t('pluginRollback')}</span></Button>}</Stack>
    </SettingsRow>;
});

function Editor({ detail, url, onBack, form, footerSlot, onSync, syncError }: EditorProps & {
    detail: PluginDetail; url: string; onSync: () => void; syncError: ErrorInfo | null;
}) {
    const { t } = useTheme();
    const { showConfirm } = useModalContext();
    const { pluginBusy: busy, setPluginBusy: setBusy, setPluginForm, pluginDirty } = useAdminAgentSettings();
    const enabled = form.enabled ?? detail.enabled;
    const availability = form.availability ?? detail.available_to;
    const edits = form.connectors;
    const credentialForm = useRef<HTMLFormElement | null>(null);
    const [hasPendingToken, setHasPendingToken] = useState(false);
    const id = useId();
    const sourceForm = useRef<HTMLFormElement>(null);
    const credential = useRepositoryCredential();
    const dirty = pluginDirty || hasPendingToken || credential.pending;
    // Both have no repository; what ships with Atlas can only be switched and limited.
    const platform = detail.source === 'platform';
    const uploaded = detail.source === 'upload' || platform;
    // An upload's revisions are versions (content hashes), not commits.
    const liveLabel = uploaded ? 'pluginLiveVersion' : 'pluginLive';
    const noRevision = t(uploaded ? 'pluginNoVersion' : 'pluginNoCommit');
    const repository = (form.repository ?? detail.repository_url ?? '').trim();
    const branch = (form.branch ?? detail.branch ?? '').trim();
    const changingSource = !uploaded && repository !== detail.repository_url;
    const sourceReady = uploaded || (!!repository && !!branch);
    const [error, setError] = useState<ErrorInfo | null>(null);
    const bindCredentialForm = useCallback((node: HTMLFormElement | null) => {
        credentialForm.current = node;
        if (!node) setHasPendingToken(false);
    }, []);
    function updatePendingTokens() {
        const fields = credentialForm.current?.elements ?? [];
        setHasPendingToken(Array.from(fields).some(field => field instanceof HTMLInputElement && field.type === 'password' && !!field.value));
    }
    const [review, setReview] = useState(detail.draft ? 'draft' : 'live');
    const snapshot = review === 'draft' ? detail.draft : detail.live;
    const revisions = detail.revisions ?? [];
    const count = usePluginRowCount(revisions.length);
    const settings = useMemo(() => new Map(detail.connector_settings?.map(c => [connectorKey(c.name, c.url), c])), [detail.connector_settings]);

    function editConnector(saved: ConnectorSetting, value: ConnectorEdit) {
        const key = connectorKey(saved.name, saved.url);
        const connectors = { ...edits };
        if (value.enabled === saved.enabled && value.policy === saved.policy && value.bearer_token !== '') delete connectors[key];
        else connectors[key] = { name: saved.name, url: saved.url, enabled: value.enabled, policy: value.policy,
            ...(value.bearer_token === '' && { bearer_token: '' }) };
        setPluginForm({ ...form, connectors });
    }

    const run = useCallback(async (action: () => Promise<unknown>, finish: () => void) => {
        setBusy(true);
        setError(null);
        try {
            await action();
            setBusy(false);
            finish();
        } catch (failure) {
            const { status, code } = errorInfo(failure);
            setError({ status, code });
            setBusy(false);
        }
    }, [setBusy]);

    const refreshDetail = useCallback(() => {
        setPluginForm(current => current?.kind === 'edit' && current.item.id === detail.id
            ? { ...current, generation: current.generation + 1 } : current);
    }, [setPluginForm, detail.id]);
    const zip = usePluginZipUpload(detail.id, refreshDetail, dirty);
    const activate = useCallback((commit: string) => {
        void run(() => axios.post(url + '/activate', { commit }), refreshDetail);
    }, [run, url, refreshDetail]);

    async function save() {
        if (busy || !dirty || !sourceReady) return;
        const auth = credential.take();
        const changes = { ...edits };
        for (const [name, { url }] of Object.entries(snapshot?.connectors ?? {})) {
            const key = connectorKey(name, url);
            const field = credentialForm.current?.elements.namedItem(key);
            if (!(field instanceof HTMLInputElement) || !field.value) continue;
            const configured = changes[key] ?? settings.get(key);
            changes[key] = { name, url, enabled: configured?.enabled ?? false, policy: configured?.policy ?? 'always_ask',
                bearer_token: field.value };
            field.value = '';
        }
        setHasPendingToken(false);
        const connectors = Object.values(changes);
        if (!sourceForm.current?.reportValidity()) return;
        if (changingSource && !await showConfirm(t('pluginMoveWarning'), t('pluginMoveTitle'),
            { tone: 'destructive', confirmLabel: t('save') })) return;
        void run(() => axios.put(url, {
            ...(form.enabled !== undefined && { enabled }),
            ...(form.availability !== undefined && { available_to: availability }),
            ...(changingSource && { repository_url: repository }),
            ...(!uploaded && branch !== detail.branch && { branch }),
            ...(form.schedule !== undefined && { sync_schedule: form.schedule }),
            ...(form.autoActivate !== undefined && { auto_activate: form.autoActivate }),
            ...(!changingSource && auth && { credential: auth }),
            ...(!changingSource && connectors.length > 0 && { connectors }),
        }), onBack);
    }

    async function remove() {
        if (await showConfirm(t('pluginDeleteConfirm').replace('{name}', () => detail.name), t('pluginDelete'),
            { tone: 'destructive', confirmLabel: t('delete') })) void run(() => axios.delete(url), onBack);
    }

    const overview = <Stack>
        <p className="m-0 text-sm text-on-surface-variant">{t(platform ? 'pluginPlatformHint' : uploaded ? 'pluginUploadFooterHint' : 'pluginFooterHint')}</p>
        <PanelSection title={t('pluginAvailability')}>
            <SettingsRow label={t('pluginEnabled')} labelId={id + '-enabled'} description={<span id={id + '-enabled-help'}>{t('pluginEnabledHelp')}</span>}
                control={<Switch aria-labelledby={id + '-enabled'} aria-describedby={id + '-enabled-help'} checked={enabled} disabled={busy}
                    onCheckedChange={next => setPluginForm({ ...form, enabled: next === detail.enabled ? undefined : next })} />} />
            <SelectFieldRow label={t('admAgentAvailability')} help={t('pluginAvailabilityHelp')} value={availability} disabled={busy}
                options={[{ value: 'all', label: t('admAgentAll') }, { value: 'admins', label: t('admAgentAdmins') }]}
                onValueChange={value => setPluginForm({ ...form, availability: value === detail.available_to ? undefined : value as PluginDetail['available_to'] })} />
        </PanelSection>
        <form id={id} method="post" noValidate ref={sourceForm} onSubmit={event => { event.preventDefault(); void save(); }}>
            {!uploaded && <Stack><PluginSourceFields form={form} detail={detail} busy={busy} credential={credential} /></Stack>}
        </form>
        {platform ? null : uploaded ? <PanelSection title={t('pluginUploadVersion')} hint={t('pluginUploadVersionHelp')}>
            <PluginZipDropzone zip={zip} showError={false} title={t('pluginUploadVersionTitle')} hint={t('pluginUploadHint')} />
        </PanelSection> : <PluginWebhook item={detail} url={url} changingSource={changingSource} />}
        {!platform && <PanelSection title={t('pluginHistory')}>
            <PluginSyncStatus item={detail} />
            <SettingsRow label={t(liveLabel)}><code className="break-all">{detail.live_commit ?? noRevision}</code></SettingsRow>
            <SettingsRow label={t(uploaded ? 'pluginNewestVersion' : 'pluginNewest')}><code className="break-all">{detail.newest_commit ?? noRevision}</code></SettingsRow>
            {detail.draft && detail.newest_commit && <SettingsRow label={t('pluginDraft')} description={t('pluginWaiting')}>
                <Stack align="start"><Button disabled={busy || dirty || review !== 'draft' || !!revisions.find(r => r.commit === detail.newest_commit)?.validation_error} onClick={() => activate(detail.newest_commit!)}>{t('pluginActivate')}</Button></Stack></SettingsRow>}
            {revisions.slice(0, count).map(revision =>
                <RevisionRow key={revision.commit} revision={revision} live={revision.commit === detail.live_commit}
                    newest={revision.commit === detail.newest_commit} blocked={busy || dirty || !!revision.validation_error} liveLabel={liveLabel} onActivate={activate} />)}
        </PanelSection>}
    </Stack>;

    return <Stack className="break-words" gap="lg">
        <PluginHeader title={detail.name} onBack={onBack} busy={busy} description={detail.description}
            badges={<>{snapshot?.manifest.version && <Badge>v{snapshot.manifest.version.replace(/^v/i, '')}</Badge>}<PluginStateBadge item={detail} /></>} />
        {syncError && (!detail.last_sync_error || detail.last_sync_error !== syncError.code) &&
            <Alert tone="error">{userErrorMessage(syncError, t)}</Alert>}
        {error != null && <Alert tone="error">{userErrorMessage(error, t)}</Alert>}
        {zip.error && <Alert tone="error">{zip.error}</Alert>}
        {detail.draft && detail.live && <SelectFieldRow label={t('pluginReview')} value={review} onValueChange={setReview}
            options={[{ value: 'draft', label: t('pluginDraft') }, { value: 'live', label: t(liveLabel) }]} />}
        <PluginSnapshotView key={review} overview={overview} snapshot={snapshot} settings={settings} edits={edits} onChange={editConnector} disabled={busy || changingSource}
            otherSnapshot={review === 'draft' ? detail.live : detail.draft} otherLabel={t(review === 'draft' ? liveLabel : 'pluginDraft')}
            credentialFormRef={bindCredentialForm} onTokenChange={updatePendingTokens} onSave={save} />
        <FooterActions slot={footerSlot}>
            {!platform && <Button variant="ghost" className="text-error" onClick={remove} disabled={busy}>{t('pluginDelete')}</Button>}
            <Button variant="outline" onClick={onBack} disabled={busy}>{t(dirty ? 'cancel' : 'done')}</Button>
            {platform ? null : uploaded
                ? <Button variant="outline" disabled={busy || dirty} onClick={zip.browse}><Upload aria-hidden="true" />{t('pluginUploadVersion')}</Button>
                : <Button variant="outline" disabled={busy || dirty} onClick={onSync}><RefreshCw aria-hidden="true" />{t('pluginSync')}</Button>}
            <Button type="submit" form={id} disabled={!dirty || busy || !sourceReady}>{t('saveSettings')}</Button>
        </FooterActions>
    </Stack>;
}
