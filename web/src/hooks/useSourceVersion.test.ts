import { describe, it, expect, vi, beforeEach } from 'vitest';
import { renderHook, waitFor } from '@testing-library/react';
import axios, { AxiosError, AxiosHeaders } from 'axios';
import { clearSourceVersionCache, useSourceVersion } from './useSourceVersion';

vi.mock('axios', async (importOriginal) => {
    const real = await importOriginal<typeof import('axios')>();
    return { ...real, default: { ...real.default, get: vi.fn(), isAxiosError: real.isAxiosError } };
});

const status = (code: number) => new AxiosError('x', String(code), undefined, undefined,
    { status: code, statusText: '', data: {}, headers: {}, config: { headers: new AxiosHeaders() } });

describe('useSourceVersion', () => {
    beforeEach(() => { clearSourceVersionCache(); vi.mocked(axios.get).mockReset(); });

    it('returns the server state and asks once per id', async () => {
        vi.mocked(axios.get).mockResolvedValue({ data: { state: 'replaced', oldVersion: true, replacedBy: 'n' } });
        const a = renderHook(() => useSourceVersion('f1'));
        expect(a.result.current.loading).toBe(true);
        await waitFor(() => expect(a.result.current).toEqual({ version: { state: 'replaced', oldVersion: true, replacedBy: 'n' }, loading: false }));
        const b = renderHook(() => useSourceVersion('f1'));
        await waitFor(() => expect(b.result.current.version?.state).toBe('replaced'));
        expect(axios.get).toHaveBeenCalledTimes(1);
    });

    it('reads a 404 as gone, and any other failure as unknown (asked again)', async () => {
        vi.mocked(axios.get).mockRejectedValueOnce(status(404)).mockRejectedValueOnce(status(500)).mockResolvedValueOnce({ data: { state: 'current' } });
        const gone = renderHook(() => useSourceVersion('f404'));
        await waitFor(() => expect(gone.result.current.version).toEqual({ state: 'gone' }));
        const unknown = renderHook(() => useSourceVersion('f500'));
        await waitFor(() => expect(axios.get).toHaveBeenCalledTimes(2));
        await waitFor(() => expect(unknown.result.current).toEqual({ version: null, loading: false }));
        const again = renderHook(() => useSourceVersion('f500'));
        await waitFor(() => expect(again.result.current.version).toEqual({ state: 'current' }));
    });
});
