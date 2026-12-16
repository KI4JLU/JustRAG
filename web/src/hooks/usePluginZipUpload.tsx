import { useRef, useState } from 'react';
import axios from 'axios';
import { Input } from '@ki4jlu/design-system';
import { useAdminAgentSettings } from '../contexts/AdminAgentSettingsContext';
import { useTheme } from '../contexts/ThemeContext';
import { adminPluginsUrl } from './useAgentPlugins';
import { userErrorMessage } from '../utils/userErrors';

/** The server's limit for one zip (agentplugin.MaxArchive). */
export const MAX_PLUGIN_ZIP = 8 * 1024 * 1024;

export interface PluginUploadResult { id: string; commit: string }

/**
 * Uploads a plugin zip: without `pluginId` it creates an uploaded plugin, with
 * it a new draft revision. Returns the hidden file picker to render, `browse`
 * to open it, and the last error. `blocked` (unsaved edits) refuses a pick or
 * drop as the disabled buttons do.
 */
export function usePluginZipUpload(pluginId: string | undefined, onUploaded: (result: PluginUploadResult, file: File) => void, blocked = false) {
    const { t } = useTheme();
    const { pluginBusy: busy, setPluginBusy: setBusy } = useAdminAgentSettings();
    const input = useRef<HTMLInputElement>(null);
    const [error, setError] = useState('');
    async function upload(file: File | undefined) {
        if (!file || busy || blocked) return;
        setError('');
        if (!/\.zip$/i.test(file.name)) return setError(t('pluginUploadZipOnly'));
        if (file.size > MAX_PLUGIN_ZIP) return setError(t('pluginUploadTooLarge'));
        const form = new FormData();
        form.append('file', file);
        setBusy(true);
        try {
            const url = adminPluginsUrl + (pluginId ? '/' + encodeURIComponent(pluginId) : '') + '/upload';
            const { data } = await axios.post<PluginUploadResult>(url, form);
            setBusy(false);
            onUploaded(data, file);
        } catch (failure) {
            setError(userErrorMessage(failure, t));
            setBusy(false);
        }
    }
    // The file picker behind the dropzone and the upload buttons, never shown itself.
    const picker = <Input ref={input} type="file" accept=".zip,application/zip" hidden tabIndex={-1} aria-hidden="true"
        onChange={event => {
            void upload(event.target.files?.[0]);
            event.target.value = '';
        }} />;
    return { busy, blocked, error, picker, upload, browse: () => { if (!busy && !blocked) input.current?.click(); } };
}
