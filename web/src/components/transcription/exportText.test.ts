import { describe, expect, it } from 'vitest';
import { fileNameWith } from './exportText';

describe('fileNameWith', () => {
  it('swaps the audio extension for .txt', () => {
    expect(fileNameWith('Sitzung.mp3', 'txt')).toBe('Sitzung.txt');
    expect(fileNameWith('a.b.wav', 'txt')).toBe('a.b.txt');
  });

  it('keeps a name without an extension and falls back for a blank one', () => {
    expect(fileNameWith('Aufnahme', 'txt')).toBe('Aufnahme.txt');
    expect(fileNameWith('.mp3', 'txt')).toBe('.mp3.txt');
    expect(fileNameWith('  ', 'txt')).toBe('transkription.txt');
  });
});
