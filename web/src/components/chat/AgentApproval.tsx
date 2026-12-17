import { memo, useState } from 'react';
import { ChevronRight, SquareTerminal, Wrench } from 'lucide-react';
import { Badge, Button, Card, CodeBlock, Collapsible, CollapsibleContent, CollapsibleTrigger, Stack } from '@ki4jlu/design-system';
import { RequestCard } from '../agentSteps/RequestCard';
import { approvalTool, type AgentInterrupt, type QuestionApproval, type ToolDecision } from '../../chatTurns/agent';
import { skillScriptApproval } from './skillScriptApproval';
import { toolApprovalView, toolLabel } from './toolApproval';
import { useTheme } from '../../contexts/ThemeContext';

export function AgentApproval({ pause, decision, allowChat, busy, onChoose, onUndo, waitingOthers = false }: {
  pause: AgentInterrupt; decision?: ToolDecision; allowChat: boolean; busy: boolean; onChoose: (decision: ToolDecision) => void;
  /** Takes a decision back while other requests of the pause are still open. */
  onUndo?: () => void;
  /** Other requests of the same pause still wait: the run goes on once every one is decided. */
  waitingOthers?: boolean;
}) {
  const { t } = useTheme();
  const [expanded, setExpanded] = useState(false);
  const tool = approvalTool(pause);
  const custom = tool === 'run_skill_script' ? skillScriptApproval(pause, allowChat, t) : undefined;
  const view = custom ? undefined : toolApprovalView(pause, tool, t);
  const python = tool === 'code_exec' || !!custom;
  const args = pause.metadata?.request?.originalFunctionCall?.args;
  const code = view ? undefined : custom ? custom.code : python ? (typeof args?.code === 'string' ? args.code : '') : JSON.stringify(args ?? {}, null, 2);
  const canApprove = view ? (view.subject === undefined || !!view.subject) : custom ? code !== undefined : !!code;
  const policy = custom ? custom.policy : t('agentApprovalPolicy');
  const lines = code ? code.split('\n').length : 0;
  // The one request card (RequestCard): the call's details, then the decision.
  return <RequestCard testId="agent-approval" icon={python ? <SquareTerminal aria-hidden="true" /> : <Wrench aria-hidden="true" />}
    title={custom?.title ?? view?.title ?? (python ? t('agentApprovalTitle') : t('agentToolTitle').replace('{tool}', () => tool))}
    description={custom?.description ?? view?.description ?? t(python ? 'agentApprovalExplain' : 'agentToolExplain')}
    badge={decision ? t(!decision.approved ? 'agentDenied' : decision.scope === 'chat' ? 'agentAllowedChat' : 'agentAllowedOnce') : t('agentAwaitingApproval')}
    badgeTone={decision ? (decision.approved ? 'success' : 'error') : 'warning'}
    // A decided request says so at once; the run goes on when the last open one is decided.
    footnote={decision ? (waitingOthers ? t('agentApprovalWaitingOthers') : undefined) : policy || undefined}
    actions={decision ? (onUndo && <Button variant="ghost" size="sm" disabled={busy} onClick={onUndo}>{t('agentApprovalChange')}</Button>) : <>
        <Button disabled={busy || !canApprove}
          onClick={() => onChoose({ approved: true, scope: 'once' })}>{t('agentAllowOnce')}</Button>
        {allowChat && <Button variant="outline" disabled={busy || !canApprove}
          onClick={() => onChoose({ approved: true, scope: 'chat' })}>{t('agentAllowChat')}</Button>}
        <Button variant="ghost" disabled={busy}
          onClick={() => onChoose({ approved: false })}>{t('agentDeny')}</Button>
    </>}>
      {custom?.details}
      {view?.subject !== undefined && <p className="m-0 break-all text-[14px]">{view.subject}</p>}
      {view?.tools && <p className="m-0 text-[13px]">{t('agentDelegateTools')}: {view.tools.join(', ') || t('admAgentNoTools')}</p>}
      {view?.prompt && <Collapsible open={expanded} onOpenChange={setExpanded}>
        <CollapsibleTrigger asChild><Button type="button" variant="ghost" size="sm">
          <ChevronRight aria-hidden="true" className={expanded ? 'rotate-90 transition-transform' : 'transition-transform'} />
          {t(expanded ? 'agentSubtaskHide' : 'agentSubtaskShow')}
        </Button></CollapsibleTrigger>
        <CollapsibleContent><p className="m-0 max-h-80 overflow-y-auto text-[13px] break-words whitespace-pre-wrap">{view.prompt}</p></CollapsibleContent>
      </Collapsible>}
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
  </RequestCard>;
}

export const ApprovalResult = memo(function ApprovalResult({ approval }: { approval: QuestionApproval }) {
  const { t } = useTheme();
  const { tool, approved, scope } = approval;
  const label = toolLabel(tool, t);
  return <Card className="px-4 py-3">
    <Stack direction="row" gap="sm" wrap align="center">
      <Badge tone={approved ? 'success' : 'error'}>{t(!approved ? 'agentDenied' : scope === 'chat' ? 'agentAllowedChat' : 'agentAllowedOnce')}</Badge>
      <span className="text-[13px] text-on-surface-variant">{approved ? (tool === 'code_exec' ? t('agentCodeEnvironment') : label)
        : tool === 'code_exec' ? t('agentCodeDenied') : t('agentToolDenied').replace('{tool}', () => label)}</span>
    </Stack>
  </Card>;
});
