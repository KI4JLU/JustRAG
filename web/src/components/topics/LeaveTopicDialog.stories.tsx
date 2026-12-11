import type { Meta, StoryObj } from '@storybook/react-vite';
import { expect, fn, screen, within } from 'storybook/test';
import { LeaveTopicDialog } from './LeaveTopicDialog';

const meta = {
  title: 'Topics/Leave dialog',
  component: LeaveTopicDialog,
  beforeEach: () => { localStorage.setItem('language', 'de'); },
  args: {
    name: 'IT-Handbuch',
    availability: 'public',
    chatCount: 3,
    canKeepChats: true,
    onClose: fn(),
  },
} satisfies Meta<typeof LeaveTopicDialog>;

export default meta;
type Story = StoryObj<typeof meta>;

export const KeepChats: Story = {
  play: async ({ userEvent, args }) => {
    const dialog = within(await screen.findByRole('alertdialog', { name: '„IT-Handbuch“ verlassen?' }));
    await expect(dialog.getByRole('button', { name: 'Abbrechen' })).toHaveFocus();
    await expect(dialog.getByRole('checkbox', { name: 'Meine 3 Chats in diesem Thema löschen' })).not.toBeChecked();
    await userEvent.click(dialog.getByRole('button', { name: 'Verlassen' }));
    await expect(args.onClose).toHaveBeenCalledWith(false);
  },
};

export const DeleteChats: Story = {
  play: async ({ userEvent, args }) => {
    const dialog = within(await screen.findByRole('alertdialog'));
    await userEvent.click(dialog.getByRole('checkbox'));
    await userEvent.click(dialog.getByRole('button', { name: 'Verlassen' }));
    await expect(args.onClose).toHaveBeenCalledWith(true);
  },
};

/** A private or staged topic: the chats cannot stay, leaving deletes them. */
export const ChatsDeleted: Story = {
  args: { availability: 'private', canKeepChats: false },
  play: async ({ userEvent, args }) => {
    const dialog = within(await screen.findByRole('alertdialog'));
    await expect(dialog.queryByRole('checkbox')).toBeNull();
    await expect(dialog.getByText('Deine 3 Chats in diesem Thema werden dabei gelöscht.')).toBeVisible();
    await userEvent.click(dialog.getByRole('button', { name: 'Verlassen' }));
    await expect(args.onClose).toHaveBeenCalledWith(true);
  },
};

export const WithoutChats: Story = {
  args: { availability: 'private', chatCount: 0, canKeepChats: false },
  play: async () => {
    const dialog = within(await screen.findByRole('alertdialog'));
    await expect(dialog.queryByRole('checkbox')).toBeNull();
  },
};
