import { Stack } from '@ki4jlu/design-system';
import type { AgentInterrupt } from '../../chatTurns/agent';

interface ScriptPreview {
  plugin: string;
  skill: string;
  path: string;
  commit: string;
  command: string;
  script: string;
  args: string[];
  stdin: string;
  script_truncated: boolean;
  script_size_bytes: number;
}

function isPreview(value: unknown): value is ScriptPreview {
  if (!value || typeof value !== 'object') return false;
  const p = value as Record<string, unknown>;
  return ['plugin', 'skill', 'path', 'commit', 'command'].every(key => typeof p[key] === 'string' && p[key] !== '')
    && typeof p.script === 'string' && typeof p.stdin === 'string'
    && Array.isArray(p.args) && p.args.every(arg => typeof arg === 'string')
    && typeof p.script_truncated === 'boolean' && typeof p.script_size_bytes === 'number';
}

// Only server-resolved script details describe the code that the user is authorizing.
export function skillScriptApproval(pause: AgentInterrupt, allowChat: boolean, t: (key: string) => string) {
  const preview = pause.metadata?.request?.toolConfirmation?.payload;
  if (!isPreview(preview)) return { title: t('pluginScriptTool'), description: t('pluginScriptPreviewMissing'), code: undefined };
  return {
    title: t('pluginScriptTitle').replace('{skill}', () => preview.skill),
    description: t('pluginScriptExplain').replace('{plugin}', () => preview.plugin),
    code: preview.script,
    previewNote: preview.script_truncated ? t('pluginScriptTruncated').replace('{size}', String(preview.script_size_bytes)) : undefined,
    policy: allowChat ? t('pluginScriptChatHint') : undefined,
    details: <Stack gap="sm" className="break-all">
      <span className="text-xs font-medium text-on-surface-variant">{t('pluginScriptCommands')}</span>
      <pre className="m-0 flex gap-2 rounded-xl bg-surface-container px-3 py-2 font-mono text-[13px] whitespace-pre-wrap"><span aria-hidden="true" className="text-on-surface-variant">$</span><code>{preview.command}</code></pre>
      <small className="text-on-surface-variant">{preview.path} · <code title={preview.commit}>{preview.commit.slice(0, 8)}</code></small>
      {preview.args.length > 0 && <small className="text-on-surface-variant">{t('pluginScriptArgs')} · <code>{JSON.stringify(preview.args)}</code></small>}
      {preview.stdin && <Stack gap="sm"><span className="text-xs font-medium text-on-surface-variant">{t('pluginScriptInput')}</span><pre className="m-0 whitespace-pre-wrap">{preview.stdin}</pre></Stack>}
    </Stack>,
  };
}
