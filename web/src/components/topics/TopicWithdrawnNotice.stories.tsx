import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect } from 'storybook/test';
import { TopicWithdrawnNotice } from './TopicWithdrawnNotice';

const meta = {
  title: 'Topics/Withdrawn notice',
  component: TopicWithdrawnNotice,
  args: { agent: 'Atlas' },
  beforeEach: () => { localStorage.setItem('language', 'de'); },
} satisfies Meta<typeof TopicWithdrawnNotice>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Withdrawn: Story = {
  play: async ({ canvas }) => {
    await expect(canvas.getByRole('status')).toHaveTextContent('Dieses Thema wird gerade überarbeitet. Atlas kann es im Moment nicht durchsuchen.');
  },
};
