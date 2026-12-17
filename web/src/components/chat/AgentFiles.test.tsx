import { Blob as BinaryBlob } from 'node:buffer';
import sharp from 'sharp';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import axios from 'axios';
import { AgentFiles, AgentFileSection } from './AgentFiles';
import { triggerDownload } from '../../utils/exportAnswer';

vi.mock('axios');
vi.mock('../../utils/exportAnswer', () => ({ triggerDownload: vi.fn() }));
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (key: string) => key === 'agentDownload' ? 'Download {name}' : key }) }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ error: vi.fn() }) }));
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

it('fetches nearby images once per id and offers downloads for truncated images', async () => {
  const image = sharp({ create: { width: 2, height: 2, channels: 3, background: 'white' } });
  const png = await image.png().toBuffer();
  const jpeg = await image.jpeg().toBuffer();
  const blobs = [png, jpeg, Buffer.from('<svg/>'), Buffer.from('<h1>page</h1>'), Buffer.from('%PDF'),
    Buffer.from('<svg/>'), png.subarray(0, 24)].map(bytes => new BinaryBlob([bytes]));
  const files = ['image/png', 'image/jpeg', 'image/svg+xml', 'text/html', 'application/pdf', 'image/png', 'image/png'].map((mime, i) =>
    ({ userFileId: String(i), name: ['graph.png', 'photo.jpg', 'vector.svg', 'page.html', 'report.pdf', 'disguised.png', 'partial.png'][i], mime, size: blobs[i].size }));
  files.push({ ...files[0], name: 'alias.png' });
  vi.mocked(axios.get).mockImplementation(async url => ({ data: blobs[Number(url.split('/').at(-2))] }));
  const urls = new Map<string, BinaryBlob>();
  vi.spyOn(URL, 'createObjectURL').mockImplementation(blob => {
    const url = `blob:test-${urls.size}`;
    urls.set(url, blob as unknown as BinaryBlob);
    return url;
  });
  const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
  // jsdom has no image decoder. Decode the actual object URL bytes with libvips.
  vi.stubGlobal('Image', class {
    src = '';
    async decode() { await sharp(Buffer.from(await urls.get(this.src)!.arrayBuffer())).raw().toBuffer(); }
  });
  const enter: (() => void)[] = [];
  vi.stubGlobal('IntersectionObserver', class {
    callback: (entries: { isIntersecting: boolean }[]) => void;
    constructor(callback: (entries: { isIntersecting: boolean }[]) => void) { this.callback = callback; }
    observe() { enter.push(() => this.callback([{ isIntersecting: true }])); }
    disconnect() {}
  });
  const view = render(<AgentFiles files={files} inline />);
  expect(axios.get).not.toHaveBeenCalled();
  act(() => { enter[0](); enter.at(-1)!(); });
  await waitFor(() => expect(screen.getAllByRole('img')).toHaveLength(2));
  expect(axios.get).toHaveBeenCalledTimes(1);
  act(() => { enter.slice(1, -1).forEach(show => show()); });
  await waitFor(() => expect(revoke).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(screen.getAllByRole('img').map(img => img.getAttribute('alt'))).toEqual(['graph.png', 'photo.jpg', 'alias.png']));
  expect(axios.get).toHaveBeenCalledTimes(4);
  fireEvent.click(screen.getByRole('button', { name: 'Download partial.png' }));
  await waitFor(() => expect(triggerDownload).toHaveBeenCalledWith(blobs[6], 'partial.png'));
  view.unmount();
  await waitFor(() => expect(revoke).toHaveBeenCalledTimes(3));
});

it('lists the AI outputs from the transcript in Files, preserving aliases and omitting repeats', () => {
  const file = { userFileId: 'a', name: 'first.csv', mime: 'text/csv', size: 18 };
  render(<AgentFileSection messages={[
    { role: 'user', content: '', attachments: [{ ...file, name: 'input.csv' }] },
    { role: 'ai', content: '', attachments: [file, { ...file, name: 'alias.csv' }] },
    { role: 'ai', content: '', attachments: [file] },
  ]} />);
  expect(screen.getAllByRole('button').map(el => el.getAttribute('aria-label'))).toEqual(['Download first.csv', 'Download alias.csv']);
});
