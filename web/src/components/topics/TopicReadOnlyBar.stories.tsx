import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect } from 'storybook/test';
import { TopicReadOnlyBar } from './TopicReadOnlyBar';

const meta = {
  title: 'Topics/Read-only bar',
  component: TopicReadOnlyBar,
  beforeEach: () => { localStorage.setItem('language', 'de'); },
} satisfies Meta<typeof TopicReadOnlyBar>;

export default meta;
type Story = StoryObj<typeof meta>;

export const NotPublished: Story = {
  play: async ({ canvas }) => {
    await expect(canvas.getByRole('status')).toHaveTextContent('Dieses Thema ist gerade nicht veröffentlicht.');
    await expect(canvas.queryByRole('button')).toBeNull();
  },
};
