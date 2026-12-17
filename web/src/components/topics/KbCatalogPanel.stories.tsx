import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fn, within } from 'storybook/test';
import { KbSearchProvider } from '../../contexts/KbSearchContext';
import { useKbSearchState } from '../../hooks/useKbSearchState';
import KbCatalogPanel from './KbCatalogPanel';

const meta = {
  title: 'Topics/Discover catalog',
  component: KbCatalogPanel,
  beforeEach: () => { localStorage.setItem('language', 'de'); },
  parameters: {
    api: {
      kbCategories: [],
      kbCatalog: [
        { id: 'public-1', name: 'Barrierefrei studieren', description: 'Hilfen und Anlaufstellen für dein Studium.', categoryIds: [], joined: false, myRole: null, isFavorite: false, admins: ['Ada Lovelace'], memberCount: 42, fileCount: 12, lastIngestedAt: '2026-11-01T10:00:00Z' },
        { id: 'public-2', name: 'IT-Handbuch', description: 'Anleitungen für die digitalen Dienste der JLU.', categoryIds: [], joined: true, myRole: 'view', isFavorite: false, admins: ['HRZ-Team', 'Max Muster'], memberCount: 214, fileCount: 48, lastIngestedAt: '2026-04-01T10:00:00Z' },
      ],
    },
  },
  args: {
    onJoinTopic: fn(async () => 'view' as const),
    onOpenKb: fn(),
  },
  decorators: [
    function WithSearch(Story) {
      const search = useKbSearchState();
      return <KbSearchProvider value={search}><Story /></KbSearchProvider>;
    },
  ],
} satisfies Meta<typeof KbCatalogPanel>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Cards: Story = {
  play: async ({ canvas, userEvent, args }) => {
    const [card] = await canvas.findAllByTestId('catalog-entry');
    const topic = within(card);
    // No join button and no star: the card opens the info dialog, which joins.
    await expect(topic.queryByRole('button', { name: /Favorit/ })).toBeNull();
    await expect(topic.queryByRole('button', { name: 'Beitreten' })).toBeNull();
    await userEvent.click(card);
    const dialog = within(await within(document.body).findByRole('dialog'));
    await userEvent.click(dialog.getByRole('button', { name: 'Beitreten' }));
    await expect(args.onJoinTopic).toHaveBeenCalledWith('public-1');
  },
};

export const List: Story = { args: { viewMode: 'list' } };
