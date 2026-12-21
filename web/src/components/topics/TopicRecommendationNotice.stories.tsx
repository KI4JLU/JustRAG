import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fn } from 'storybook/test';
import { TopicRecommendationNotice } from './TopicRecommendationNotice';

const meta = {
  title: 'Topics/Recommendation notice',
  component: TopicRecommendationNotice,
  args: { agent: 'Atlas', name: 'Mensa Speiseplan', onJoin: fn(async () => undefined) },
  beforeEach: () => { localStorage.setItem('language', 'de'); },
} satisfies Meta<typeof TopicRecommendationNotice>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Recommended: Story = {
  play: async ({ canvas, args, userEvent }) => {
    await expect(canvas.getByRole('status')).toHaveTextContent('Atlas empfiehlt das Thema „Mensa Speiseplan“. Tritt ihm bei, damit Atlas es durchsuchen kann.');
    await userEvent.click(canvas.getByRole('button', { name: 'Beitreten' }));
    await expect(args.onJoin).toHaveBeenCalledOnce();
  },
};
