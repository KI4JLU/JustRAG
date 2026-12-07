import { memo, useState } from 'react';
import { Alert, AlertDescription, Badge, Button, Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle, CodeBlock, Collapsible, CollapsibleContent, CollapsibleTrigger, Stack } from '@ki4jlu/design-system';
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
  return <Card className="break-words">
    <CardHeader>
      <CardTitle asChild><h2>{custom?.title ?? (python ? t('agentApprovalTitle') : t('agentToolTitle').replace('{tool}', () => tool))}</h2></CardTitle>
      <CardDescription>{custom?.description ?? t(python ? 'agentApprovalExplain' : 'agentToolExplain')}</CardDescription>
    </CardHeader>
    <CardContent><Stack gap="sm">
      {custom?.details}
      {code !== undefined && <Collapsible open={expanded} onOpenChange={setExpanded}>
        <CollapsibleTrigger asChild><Button type="button" variant="ghost" size="sm">
          {python ? t(expanded ? 'agentHideCode' : 'agentShowCode') : t(expanded ? 'agentHideArgs' : 'agentShowArgs')}
        </Button></CollapsibleTrigger>
        <CollapsibleContent><CodeBlock code={code} language={python ? 'Python' : 'JSON'}
          copyLabel={t('copy')} copiedLabel={t('agentCopied')} />
          {custom?.previewNote && <small>{custom.previewNote}</small>}
        </CollapsibleContent>
      </Collapsible>}
      {policy && <small>{policy}</small>}
    </Stack></CardContent>
    <CardFooter><Stack direction="row" wrap gap="sm">
      <Button disabled={busy || !canApprove} aria-pressed={decision?.approved && decision.scope === 'once'}
        onClick={() => onChoose({ approved: true, scope: 'once' })}>{t('agentAllowOnce')}</Button>
      {allowChat && <Button variant="outline" disabled={busy || !canApprove} aria-pressed={decision?.approved && decision.scope === 'chat'}
        onClick={() => onChoose({ approved: true, scope: 'chat' })}>{t('agentAllowChat')}</Button>}
      <Button variant="outline" disabled={busy} aria-pressed={decision && !decision.approved}
        onClick={() => onChoose({ approved: false })}>{t('agentDeny')}</Button>
    </Stack></CardFooter>
  </Card>;
}

export const ApprovalResult = memo(function ApprovalResult({ approval }: { approval: QuestionApproval }) {
  const { t } = useTheme();
  const { tool, approved, scope } = approval;
  const label = tool === 'run_skill_script' ? t('pluginScriptTool') : tool;
  return <Alert tone={approved ? 'success' : 'neutral'} icon={null}>
    <AlertDescription><Stack direction="row" gap="sm" wrap align="center">
      <Badge>{t(!approved ? 'agentDenied' : scope === 'chat' ? 'agentAllowedChat' : 'agentAllowedOnce')}</Badge>
      {approved ? (tool === 'code_exec' ? t('agentCodeEnvironment') : label)
        : tool === 'code_exec' ? t('agentCodeDenied') : t('agentToolDenied').replace('{tool}', () => label)}
    </Stack></AlertDescription>
  </Alert>;
});
