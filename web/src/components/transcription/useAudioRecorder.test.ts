import { act, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useAudioRecorder } from './useAudioRecorder';

// ORACLES: the browser's events written out (a track that ends, a recorder that stops with one chunk);
// what the hook hands on (the kept file, its status).
describe('useAudioRecorder', () => {
  let ended: () => void = () => undefined;
  const trackStop = vi.fn();

  class FakeRecorder {
    static isTypeSupported = (type: string) => type === 'audio/webm;codecs=opus';
    state = 'inactive';
    ondataavailable: ((event: { data: Blob }) => void) | null = null;
    onstop: (() => void) | null = null;
    start() {
      this.state = 'recording';
    }
    stop() {
      this.state = 'inactive';
      this.ondataavailable?.({ data: new Blob(['abc']) });
      this.onstop?.();
    }
  }

  beforeEach(() => {
    trackStop.mockReset();
    const track = {
      stop: trackStop,
      addEventListener: (_: string, listener: () => void) => {
        ended = listener;
      },
    };
    Object.defineProperty(navigator, 'mediaDevices', {
      configurable: true,
      value: {
        getUserMedia: vi.fn().mockResolvedValue({ getTracks: () => [track], getAudioTracks: () => [track] }),
        enumerateDevices: vi.fn().mockResolvedValue([]),
      },
    });
    vi.stubGlobal('MediaRecorder', FakeRecorder);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('keeps what was recorded when the browser ends the microphone, and says it was interrupted', async () => {
    const onInterrupted = vi.fn();
    const { result } = renderHook(() => useAudioRecorder((at) => `Aufnahme ${at}`, onInterrupted));
    await act(() => result.current.start());
    expect(result.current.status).toBe('recording');
    act(() => ended());
    await waitFor(() => expect(result.current.status).toBe('interrupted'));
    expect(onInterrupted).toHaveBeenCalledTimes(1);
    const file = onInterrupted.mock.calls[0][0] as File;
    expect(file.name).toMatch(/^Aufnahme .+\.webm$/);
    expect(trackStop).toHaveBeenCalled();
  });

  it('only says it was interrupted when the microphone ends while nothing records', async () => {
    const onInterrupted = vi.fn();
    const { result } = renderHook(() => useAudioRecorder((at) => at, onInterrupted));
    act(() => result.current.monitor(true));
    await waitFor(() => expect(result.current.status).toBe('monitoring'));
    act(() => ended());
    expect(result.current.status).toBe('interrupted');
    expect(onInterrupted).not.toHaveBeenCalled();
  });
});
