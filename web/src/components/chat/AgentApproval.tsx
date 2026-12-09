import { memo, useState } from 'react';
import { ChevronRight, SquareTerminal, Wrench } from 'lucide-react';
import { Badge, Button, Card, CodeBlock, Collapsible, CollapsibleContent, CollapsibleTrigger, IconTile, Stack } from '@ki4jlu/design-system';
import { approvalTool, type AgentInterrupt, type QuestionApproval, type ToolDecision } from '../../chatTurns/agent';
import { skillScriptApproval } from './skillScriptApproval';
import { useTheme } from '../../contexts/ThemeContext';

export function AgentApproval({ pause, decision, allowChat, busy, onChoose }: {
  pause: AgentInterrupt; decision?: ToolDecision; allowChat: boolean; busy: boolean; onChoose: (decision: ToolDecision) => void;
}) {
  const { t } = useTheme();
  const [expanded, setExpanded] = useState(false);
  const tool = approvalTool(pause);
  const custom = tool === 'run_skill_script' ? skillScriptApproval(pause, allowChat, t) : undefined;
  const python = tool === 'code_exec' || !!custom;
  const args = pause.metadata?.request?.originalFunctionCall?.args;
  const code = custom ? custom.code : python ? (typeof args?.code === 'string' ? args.code : '') : JSON.stringify(args ?? {}, null, 2);
  const canApprove = custom ? code !== undefined : !!code;
  const policy = custom ? custom.policy : t('agentApprovalPolicy');
  const lines = code ? code.split('\n').length : 0;
  return <Card className="break-words p-4">
    <Stack gap="md">
      <Stack direction="row" gap="md" align="start">
        <IconTile tone="warning" size="md">{python ? <SquareTerminal aria-hidden="true" /> : <Wrench aria-hidden="true" />}</IconTile>
        <Stack gap="none" className="min-w-0 flex-1">
          <h2 className="m-0 text-[15px] font-semibold">{custom?.title ?? (python ? t('agentApprovalTitle') : t('agentToolTitle').replace('{tool}', () => tool))}</h2>
          <p className="m-0 text-[13px] leading-snug text-on-surface-variant">{custom?.description ?? t(python ? 'agentApprovalExplain' : 'agentToolExplain')}</p>
        </Stack>
        <Badge tone="warning">{t('agentAwaitingApproval')}</Badge>
      </Stack>
      {custom?.details}
      {code !== undefined && <Collapsible open={expanded} onOpenChange={setExpanded}>
        <CollapsibleTrigger asChild><Button type="button" variant="ghost" size="sm">
          <ChevronRight aria-hidden="true" className={expanded ? 'rotate-90 transition-transform' : 'transition-transform'} />
          {python ? t(expanded ? 'agentHideCode' : 'agentShowCode') : t(expanded ? 'agentHideArgs' : 'agentShowArgs')}
          {lines > 0 && <span className="font-normal text-on-surface-variant"> · {t(lines === 1 ? 'agentCodeLine' : 'agentCodeLines').replace('{n}', String(lines))}</span>}
        </Button></CollapsibleTrigger>
        <CollapsibleContent><CodeBlock code={code} language={python ? 'Python' : 'JSON'}
          copyLabel={t('copy')} copiedLabel={t('agentCopied')} />
          {custom?.previewNote && <small>{custom.previewNote}</small>}
        </CollapsibleContent>
      </Collapsible>}
      <Stack direction="row" wrap gap="sm" align="center">
        <Button disabled={busy || !canApprove} aria-pressed={decision?.approved && decision.scope === 'once'}
          onClick={() => onChoose({ approved: true, scope: 'once' })}>{t('agentAllowOnce')}</Button>
        {allowChat && <Button variant="outline" disabled={busy || !canApprove} aria-pressed={decision?.approved && decision.scope === 'chat'}
          onClick={() => onChoose({ approved: true, scope: 'chat' })}>{t('agentAllowChat')}</Button>}
        <Button variant="ghost" disabled={busy} aria-pressed={decision && !decision.approved}
          onClick={() => onChoose({ approved: false })}>{t('agentDeny')}</Button>
      </Stack>
      {policy && <small className="text-xs leading-snug text-on-surface-variant">{policy}</small>}
    </Stack>
  </Card>;
}

export const ApprovalResult = memo(function ApprovalResult({ approval }: { approval: QuestionApproval }) {
  const { t } = useTheme();
  const { tool, approved, scope } = approval;
  const label = tool === 'run_skill_script' ? t('pluginScriptTool') : tool;
  return <Card className="px-4 py-3">
    <Stack direction="row" gap="sm" wrap align="center">
      <Badge tone={approved ? 'success' : 'error'}>{t(!approved ? 'agentDenied' : scope === 'chat' ? 'agentAllowedChat' : 'agentAllowedOnce')}</Badge>
      <span className="text-[13px] text-on-surface-variant">{approved ? (tool === 'code_exec' ? t('agentCodeEnvironment') : label)
        : tool === 'code_exec' ? t('agentCodeDenied') : t('agentToolDenied').replace('{tool}', () => label)}</span>
    </Stack>
  </Card>;
});
