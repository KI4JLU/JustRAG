import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect } from 'storybook/test';
import type { KnowledgeBase } from '../../types';
import { TopicReleasedNotice } from './TopicReleasedNotice';

const kb = { id: 'kb', name: 'Mensa', isPublished: true, republishedAt: '2026-12-17T12:00:00Z' } as KnowledgeBase;

const meta = {
  title: 'Topics/Released-again notice',
  component: TopicReleasedNotice,
  args: { kb, messages: [{ role: 'ai', content: '', createdAt: '2026-12-17T11:00:00Z' }] },
  beforeEach: () => { localStorage.setItem('language', 'de'); },
} satisfies Meta<typeof TopicReleasedNotice>;

export default meta;
type Story = StoryObj<typeof meta>;

export const ReleasedSinceLastMessage: Story = {
  play: async ({ canvas }) => {
    await expect(canvas.getByRole('status')).toHaveTextContent('Dieses Thema wurde aktualisiert.');
  },
};

export const GoneWithTheNextMessage: Story = {
  args: { messages: [{ role: 'user', content: '', createdAt: '2026-12-17T12:30:00Z' }] },
  play: async ({ canvas }) => { await expect(canvas.queryByRole('status')).toBeNull(); },
};
