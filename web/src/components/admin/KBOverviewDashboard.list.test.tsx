import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axios from 'axios';
import KBOverviewDashboard from './KBOverviewDashboard';

vi.mock('axios');
const mockedAxios = axios as unknown as { get: ReturnType<typeof vi.fn> };

vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (k: string) => k, language: 'en' }) }));
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'op-1', role: 'superadmin' } }) }));

let mobile = false;
vi.mock('../../hooks/useIsMobile', () => ({ useIsMobile: () => mobile }));

function installMemoryStorage() {
    const map = new Map<string, string>();
    const storage: Storage = {
        get length() { return map.size; },
        clear: () => map.clear(),
        getItem: (k) => (map.has(k) ? map.get(k)! : null),
        key: (i) => Array.from(map.keys())[i] ?? null,
        removeItem: (k) => { map.delete(k); },
        setItem: (k, v) => { map.set(k, v); },
    };
    Object.defineProperty(window, 'localStorage', { value: storage, configurable: true });
}

const row = (i: number, over: object = {}) => ({
    id: `kb-${i}`, name: `KB ${String(i).padStart(3, '0')}`, ownerName: 'Ada', ownerId: 'user-1',
    isGlobal: false, isPublished: true, fileCount: 1, totalSizeBytes: 1, failedFileCount: 0, processingFileCount: 0,
    webTurns: 0, apiTurns: 0, chatCount: 0, createdAt: '2026-01-01T00:00:00Z', ...over,
});

// Five topics: two shared (one of them flagged), one global with a failed source, two private.
const small = [
    row(1, { shared: true }),
    row(2, { shared: true, injectionFlagged: 2 }),
    row(3, { isGlobal: true, failedFileCount: 1 }),
    row(4),
    row(5),
];

function serve(rows: object[]) {
    mockedAxios.get = vi.fn().mockResolvedValue({ data: { rows, queueSummary: {}, timestamp: '2026-01-01T00:00:00Z' } });
}

const bodyRows = () => screen.getAllByRole('row').slice(1);
const chip = (name: RegExp) => screen.getByRole('button', { name });

beforeEach(() => {
    mobile = false;
    installMemoryStorage();
});

describe('KBOverviewDashboard filters', () => {
    // ORACLE: the fixture above — all 5, shared 2, global 1, problems 2 (the failed and the flagged topic).
    it('counts each filter and narrows the list to it', async () => {
        serve(small);
        render(<KBOverviewDashboard />);
        await screen.findByText('KB 001');

        expect(chip(/kbFilterAll/)).toHaveTextContent('5');
        expect(chip(/kbFilterShared/)).toHaveTextContent('2');
        expect(chip(/kbFilterGlobal/)).toHaveTextContent('1');
        expect(chip(/kbFilterProblems/)).toHaveTextContent('2');
        expect(bodyRows()).toHaveLength(5);

        await userEvent.click(chip(/kbFilterShared/));
        expect(chip(/kbFilterShared/)).toHaveAttribute('aria-pressed', 'true');
        expect(bodyRows().map((r) => r.querySelector('td .font-semibold')?.textContent)).toEqual(['KB 001', 'KB 002']);

        await userEvent.click(chip(/kbFilterGlobal/));
        expect(bodyRows().map((r) => r.querySelector('td .font-semibold')?.textContent)).toEqual(['KB 003']);
    });

    it('searches the name and the owner', async () => {
        serve([...small, row(6, { name: 'Physik', ownerName: 'Grace' })]);
        render(<KBOverviewDashboard />);
        await screen.findByText('KB 001');

        await userEvent.type(screen.getByRole('searchbox'), 'grace');
        await waitFor(() => expect(bodyRows()).toHaveLength(1));
        expect(bodyRows()[0]).toHaveTextContent('Physik');
    });
});

describe('KBOverviewDashboard problems notice', () => {
    it('names the problem count and shows only those on its action, then hides', async () => {
        serve(small);
        render(<KBOverviewDashboard />);
        await screen.findByText('KB 001');

        const notice = screen.getByText('kbProblemsNotice');
        expect(notice).toBeInTheDocument();
        await userEvent.click(screen.getByRole('button', { name: 'kbProblemsShowOnly' }));

        expect(chip(/kbFilterProblems/)).toHaveAttribute('aria-pressed', 'true');
        expect(bodyRows().map((r) => r.querySelector('td .font-semibold')?.textContent)).toEqual(['KB 002', 'KB 003']);
        expect(screen.queryByText('kbProblemsNotice')).toBeNull();
    });

    it('is absent when nothing is wrong', async () => {
        serve([row(1), row(2)]);
        render(<KBOverviewDashboard />);
        await screen.findByText('KB 001');
        expect(screen.queryByText('kbProblemsNotice')).toBeNull();
    });
});

// The list renders one page, so a large deployment never mounts hundreds of rows (CLAUDE.md § Frontend performance).
describe('KBOverviewDashboard pagination', () => {
    const many = Array.from({ length: 450 }, (_, i) => row(i + 1));

    it('mounts one page of 20 out of 450, pages forward, and takes a larger page size', async () => {
        serve(many);
        render(<KBOverviewDashboard />);
        await screen.findByText('KB 001');

        expect(bodyRows()).toHaveLength(20);
        const nav = screen.getByRole('navigation', { name: 'kbPagination' });
        expect(within(nav).getByRole('button', { name: 'kbPageN' , current: 'page' })).toHaveTextContent('1');

        await userEvent.click(within(nav).getByRole('button', { name: 'kbPageNext' }));
        expect(bodyRows()).toHaveLength(20);
        expect(screen.getByText('KB 021')).toBeInTheDocument();
        expect(screen.queryByText('KB 001')).toBeNull();

        await userEvent.selectOptions(within(nav).getByLabelText('kbPageSize'), '100');
        expect(bodyRows()).toHaveLength(100);
        expect(screen.getByText('KB 001')).toBeInTheDocument(); // a new page size starts on page 1
    });

    it('goes back to page 1 when the filter changes', async () => {
        serve(many.map((r, i) => (i === 0 ? { ...r, shared: true } : r)));
        render(<KBOverviewDashboard />);
        await screen.findByText('KB 001');

        await userEvent.click(within(screen.getByRole('navigation', { name: 'kbPagination' })).getByRole('button', { name: 'kbPageNext' }));
        await userEvent.click(chip(/kbFilterShared/));
        expect(bodyRows()).toHaveLength(1);
        expect(screen.getByText('KB 001')).toBeInTheDocument();
    });
});

describe('KBOverviewDashboard on a phone', () => {
    it('renders cards instead of a table, with an always-reachable action menu', async () => {
        mobile = true;
        serve(small);
        render(<KBOverviewDashboard />);
        await screen.findByText('KB 001');

        expect(screen.queryByRole('table')).toBeNull();
        const cards = screen.getAllByRole('listitem');
        expect(cards).toHaveLength(5);
        expect(within(cards[0]).getByRole('button', { name: /KB 001/ })).toBeInTheDocument();
        // The Kennzahlen columns are a desktop affordance.
        expect(screen.queryByRole('button', { name: /kbMetricsToggle/ })).toBeNull();
    });
});

// ORACLE: the counts handed in. A topic can have failed, flagged and in-progress sources at once; every one is
// its own labelled chip, on the desktop row and on the phone card alike, not just the worst.
describe('KBOverviewDashboard with all three statuses on one topic', () => {
    const all = row(9, { failedFileCount: 2, injectionFlagged: 1, processingFileCount: 3 });

    it.each([false, true])('shows a failed, a flagged and an in-progress chip (phone: %s)', async (phone) => {
        mobile = phone;
        serve([all]);
        render(<KBOverviewDashboard />);
        await screen.findByText('KB 009');

        const item = phone ? screen.getAllByRole('listitem')[0] : bodyRows()[0];
        expect(within(item).getByLabelText('kbStatusFailed')).toHaveTextContent('2');
        expect(within(item).getByLabelText('kbStatusFlagged')).toHaveTextContent('1');
        expect(within(item).getByLabelText('kbStatusProcessing')).toHaveTextContent('3');
    });
});
