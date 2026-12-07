import { Blob as BinaryBlob } from 'node:buffer';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import axios from 'axios';
import { AgentFiles, AgentFileSection } from './AgentFiles';
import { triggerDownload } from '../../utils/exportAnswer';

vi.mock('axios');
vi.mock('../../utils/exportAnswer', () => ({ triggerDownload: vi.fn() }));
vi.mock('../../contexts/ThemeContext', () => ({ useTheme: () => ({ t: (key: string) => key === 'agentDownload' ? 'Download {name}' : key }) }));
vi.mock('../../contexts/ToastContext', () => ({ useToast: () => ({ error: vi.fn() }) }));
afterEach(() => vi.restoreAllMocks());

it('previews only verified PNG and JPEG, and downloads other files on demand', async () => {
  const files = ['image/png', 'image/jpeg', 'image/svg+xml', 'text/html', 'application/pdf', 'image/png'].map((mime, i) =>
    ({ userFileId: String(i), name: ['graph.png', 'photo.jpg', 'vector.svg', 'page.html', 'report.pdf', 'disguised.png'][i], mime, size: 20 }));
  const blobs = [new BinaryBlob([new Uint8Array([137,80,78,71,13,10,26,10])]), new BinaryBlob([new Uint8Array([255,216,255])]),
    new BinaryBlob(['<svg/>']), new BinaryBlob(['<h1>page</h1>']), new BinaryBlob(['%PDF']), new BinaryBlob(['<svg/>'])];
  vi.mocked(axios.get).mockImplementation(async url => ({ data: blobs[Number(url.split('/').at(-2))] }));
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:verified');
  const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
  const view = render(<AgentFiles files={files} inline />);
  await waitFor(() => expect(screen.getAllByRole('img').map(img => img.getAttribute('alt'))).toEqual(['graph.png', 'photo.jpg']));
  expect(screen.getAllByRole('button')).toHaveLength(6);
  expect(axios.get).toHaveBeenCalledTimes(3);
  fireEvent.click(screen.getByRole('button', { name: 'Download page.html' }));
  await waitFor(() => expect(triggerDownload).toHaveBeenCalledWith(blobs[3], 'page.html'));
  expect(axios.get).toHaveBeenLastCalledWith(expect.stringMatching(/\/api\/library\/files\/3\/download$/), { responseType: 'blob' });
  view.unmount();
  expect(revoke).toHaveBeenCalledTimes(2);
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
