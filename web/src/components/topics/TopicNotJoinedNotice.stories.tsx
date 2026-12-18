import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fn } from 'storybook/test';
import { TopicNotJoinedNotice } from './TopicNotJoinedNotice';

const meta = {
  title: 'Topics/Not joined notice',
  component: TopicNotJoinedNotice,
  args: { agent: 'Atlas', onJoin: fn(async () => undefined) },
  beforeEach: () => { localStorage.setItem('language', 'de'); },
} satisfies Meta<typeof TopicNotJoinedNotice>;

export default meta;
type Story = StoryObj<typeof meta>;

export const NotJoined: Story = {
  play: async ({ canvas, args, userEvent }) => {
    await expect(canvas.getByRole('status')).toHaveTextContent('Du bist diesem Thema nicht beigetreten. Atlas kann es erst durchsuchen, wenn du beitrittst.');
    await userEvent.click(canvas.getByRole('button', { name: 'Beitreten' }));
    await expect(args.onJoin).toHaveBeenCalledOnce();
  },
};
