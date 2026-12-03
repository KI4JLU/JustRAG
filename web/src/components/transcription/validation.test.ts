import { describe, expect, it } from 'vitest';
import { checkFile, fileKey, formatBytes, limitMegabytes } from './validation';

const MB = 1024 * 1024;

// ORACLES: the file names, types and sizes written in each case; the contract's list of formats
// (mp3, wav, m4a, mp4, ogg, webm) and limit semantics (inclusive).
describe('checkFile', () => {
  it('takes a supported extension, in any case, without a MIME type', () => {
    expect(checkFile({ name: 'Interview.MP3', type: '', size: 1 }, 500 * MB)).toBe('ok');
    expect(checkFile({ name: 'a.wav', type: '', size: 1 }, 500 * MB)).toBe('ok');
    expect(checkFile({ name: 'a.webm', type: '', size: 1 }, 500 * MB)).toBe('ok');
  });

  it('takes a supported MIME type whatever the name', () => {
    expect(checkFile({ name: 'aufnahme', type: 'audio/mpeg', size: 1 }, 500 * MB)).toBe('ok');
    expect(checkFile({ name: 'film', type: 'video/mp4', size: 1 }, 500 * MB)).toBe('ok');
  });

  it('refuses what is neither', () => {
    expect(checkFile({ name: 'notes.txt', type: 'text/plain', size: 1 }, 500 * MB)).toBe('unsupported');
    expect(checkFile({ name: 'noextension', type: '', size: 1 }, 500 * MB)).toBe('unsupported');
  });

  it('counts the limit as inclusive', () => {
    expect(checkFile({ name: 'a.mp3', type: '', size: 10 * MB }, 10 * MB)).toBe('ok');
    expect(checkFile({ name: 'a.mp3', type: '', size: 10 * MB + 1 }, 10 * MB)).toBe('tooLarge');
  });

  it('names the type before the size', () => {
    expect(checkFile({ name: 'a.txt', type: '', size: 999 * MB }, MB)).toBe('unsupported');
  });
});

describe('fileKey', () => {
  it('is the same for the same name, size and modification time only', () => {
    const a = { name: 'a.mp3', size: 1, lastModified: 5 };
    expect(fileKey(a)).toBe(fileKey({ ...a }));
    expect(fileKey(a)).not.toBe(fileKey({ ...a, size: 2 }));
    expect(fileKey(a)).not.toBe(fileKey({ ...a, lastModified: 6 }));
    expect(fileKey(a)).not.toBe(fileKey({ ...a, name: 'b.mp3' }));
  });
});

describe('formatBytes', () => {
  it('uses the unit that fits', () => {
    expect(formatBytes(512)).toBe('512 B');
    expect(formatBytes(2048)).toBe('2 KB');
    expect(formatBytes(5 * MB + MB / 2)).toBe('5.5 MB');
    expect(formatBytes(3 * 1024 * MB)).toBe('3.0 GB');
  });

  it('is empty for a size that is none', () => {
    expect(formatBytes(-1)).toBe('');
    expect(formatBytes(Number.NaN)).toBe('');
  });
});

describe('limitMegabytes', () => {
  it('rounds down to whole megabytes', () => {
    expect(limitMegabytes(500 * MB)).toBe(500);
    expect(limitMegabytes(25 * MB + 1000)).toBe(25);
  });
});
