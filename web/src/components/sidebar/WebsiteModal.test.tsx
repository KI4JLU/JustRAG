import { beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { WebsiteModal } from './WebsiteModal';
import type { WebsiteFailure } from '../../utils/websiteLinks';

vi.mock('../../contexts/ThemeContext', () => ({
    useTheme: () => ({ t: (k: string) => (k === 'websiteLinkInvalid' ? 'invalid {name}' : k === 'websiteLinkRemove' ? 'remove {name}' : k) }),
}));
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => toast }));

beforeEach(() => { for (const fn of Object.values(toast)) fn.mockReset(); });

const field = () => screen.getByRole<HTMLInputElement>('combobox', { name: 'websiteLinks' });
const add = () => screen.getByRole('button', { name: 'websiteAdd' });
const chips = () => {
    const list = screen.queryByRole('list', { name: 'websiteLinksEntered' });
    return list ? within(list).getAllByRole('listitem').map(c => [c.getAttribute('title'), c.dataset.tone]) : [];
};
const setup = (failed: WebsiteFailure[] = []) => {
    const onAdd = vi.fn().mockResolvedValue(failed);
    const onClose = vi.fn();
    render(<WebsiteModal show onClose={onClose} onAdd={onAdd} />);
    return { onAdd, onClose };
};

// Oracle: the decision that a link becomes a chip as it is entered (like a
// name in „Mitglieder hinzufügen"), an invalid one red at that point.
describe('WebsiteModal entering links', () => {
    it.each([',', ' ', '{Enter}', '{Tab}'])('turns a typed link into a chip on %j', async (end) => {
        const { onAdd } = setup();
        await userEvent.type(field(), `a.de${end}`);
        expect(chips()).toEqual([['https://a.de/', 'default']]);
        expect(field().value).toBe('');
        expect(onAdd).not.toHaveBeenCalled();
    });

    it('turns pasted links into chips at once, the invalid one red', async () => {
        setup();
        await userEvent.click(field());
        await userEvent.paste('https://s.de/a-1,2,druck.html, plone, b.de/x');
        expect(chips()).toEqual([
            ['https://s.de/a-1,2,druck.html', 'default'], ['plone', 'error'], ['https://b.de/x', 'default'],
        ]);
        expect(screen.getByRole('alert').textContent).toBe('invalid plone');
    });

    it('keeps each page once and removes a chip', async () => {
        setup();
        await userEvent.type(field(), 'a.de,https://a.de/#top,plone,');
        expect(chips()).toEqual([['https://a.de/', 'default'], ['plone', 'error']]);
        await userEvent.click(screen.getByRole('button', { name: 'remove plone' }));
        expect(chips()).toEqual([['https://a.de/', 'default']]);
        expect(screen.queryByRole('alert')).toBeNull();
        await userEvent.type(field(), '{Backspace}');
        expect(chips()).toEqual([]);
        expect(add()).toBeDisabled();
    });
});

// Oracle: Atlas#370, "Website dialog" and "Adding".
describe('WebsiteModal adding', () => {
    it('adds every link, the text still being typed too, and closes', async () => {
        const { onAdd, onClose } = setup();
        await userEvent.type(field(), 'a.de, https://b.de/x');
        await userEvent.click(add());
        await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
        expect(onAdd).toHaveBeenCalledWith(['https://a.de/', 'https://b.de/x']);
    });

    it('submits on Enter once nothing is being typed', async () => {
        const { onAdd } = setup();
        await userEvent.type(field(), 'a.de{Enter}{Enter}');
        await waitFor(() => expect(onAdd).toHaveBeenCalledWith(['https://a.de/']));
    });

    it('stays open with the failed and the invalid links, red, with their reasons', async () => {
        const { onAdd, onClose } = setup([{ url: 'https://b.de/x', message: 'b is gone' }]);
        await userEvent.type(field(), 'a.de,b.de/x,plone,');
        await userEvent.click(add());
        expect(onAdd).toHaveBeenCalledWith(['https://a.de/', 'https://b.de/x']);
        await waitFor(() => expect(chips()).toEqual([['https://b.de/x', 'error'], ['plone', 'error']]));
        expect([...screen.getByRole('alert').children].map(c => c.textContent)).toEqual(['b is gone', 'invalid plone']);
        expect(onClose).not.toHaveBeenCalled();
        // Adding again retries the failed page.
        await userEvent.click(add());
        expect(onAdd).toHaveBeenLastCalledWith(['https://b.de/x']);
    });

    it('sends nothing when no entry is an address', async () => {
        const { onAdd } = setup();
        await userEvent.type(field(), 'plone');
        await userEvent.click(add());
        expect(chips()).toEqual([['plone', 'error']]);
        expect(onAdd).not.toHaveBeenCalled();
    });

    it('reports failures as toasts when it was closed meanwhile', async () => {
        let finish: (f: WebsiteFailure[]) => void = () => {};
        const onAdd = () => new Promise<WebsiteFailure[]>(resolve => { finish = resolve; });
        const { rerender } = render(<WebsiteModal show onClose={vi.fn()} onAdd={onAdd} />);
        await userEvent.type(field(), 'a.de,');
        fireEvent.click(add());
        rerender(<WebsiteModal show={false} onClose={vi.fn()} onAdd={onAdd} />);
        await act(async () => finish([{ url: 'https://a.de/', message: 'a is gone' }]));
        expect(toast.error).toHaveBeenCalledWith('a is gone');
    });
});
