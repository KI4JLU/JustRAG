import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fn } from 'storybook/test';
import { TopicJoinBar } from './TopicJoinBar';

const meta = {
  title: 'Topics/Join bar',
  component: TopicJoinBar,
  beforeEach: () => { localStorage.setItem('language', 'de'); },
  args: {
    onJoin: fn(async () => 'view' as const),
  },
} satisfies Meta<typeof TopicJoinBar>;

export default meta;
type Story = StoryObj<typeof meta>;

export const PublicStartPage: Story = {
  play: async ({ canvas, userEvent, args }) => {
    await expect(canvas.getByText('Tritt dem Thema bei, um Fragen zu stellen.')).toBeVisible();
    await expect(canvas.queryByRole('button', { name: /Favorit/ })).toBeNull();
    await userEvent.click(canvas.getByRole('button', { name: 'Beitreten' }));
    await expect(args.onJoin).toHaveBeenCalledOnce();
  },
};
