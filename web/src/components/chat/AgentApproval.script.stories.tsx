import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fn, userEvent, within } from 'storybook/test';
import { AgentApproval } from './AgentApproval';
import { translations } from '../../i18n/translations';

const path = 'scripts/' + 'workday_'.repeat(12) + '.py';
const script = 'print("' + 'Monday'.repeat(36) + '")';
const meta = {
  title: 'Chat/Skill script approval',
  component: AgentApproval,
  args: {
    pause: {
      id: 'script', reason: 'tool_approval', message: '',
      metadata: { tool: 'run_skill_script', allowChat: true, request: { toolConfirmation: { payload: {
        plugin: 'Study', plugin_id: 'p', skill: 'workdays', path, commit: 'a'.repeat(40),
        command: 'python3 -- ' + path, script, args: [], stdin: '', script_truncated: false, script_size_bytes: script.length,
      } } } },
    },
    allowChat: true, busy: false, onChoose: fn(),
  },
} satisfies Meta<typeof AgentApproval>;
export default meta;

export const PhoneWidth: StoryObj<typeof meta> = {
  decorators: [(Story) => <div style={{ width: 320 }}><Story /></div>],
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    const heading = canvas.getByRole('heading', { level: 2 });
    const card = heading.closest<HTMLElement>('[data-slot="card"]')!;
    const show = canvas.getByRole('button', { name: new RegExp(translations.agentShowCode.de + '|' + translations.agentShowCode.en) });
    show.focus();
    await userEvent.keyboard('{Enter}');
    await expect(canvas.getByText(script)).toBeVisible();
    await expect(card.scrollWidth).toBeLessThanOrEqual(card.clientWidth);
    const bounds = card.getBoundingClientRect();
    for (const button of canvas.getAllByRole('button')) {
      const box = button.getBoundingClientRect();
      await expect(box.left).toBeGreaterThanOrEqual(bounds.left);
      await expect(box.right).toBeLessThanOrEqual(bounds.right);
    }
  },
};
