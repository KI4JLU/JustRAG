import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { setRecordingSession, stopRunningRecording, useRecordingSession } from './recordingSession';

afterEach(() => setRecordingSession(null));

// ORACLE: the frame learns from the card whether it records, and can stop it.
describe('recordingSession', () => {
  it('tells the frame while the card records', () => {
    const { result } = renderHook(() => useRecordingSession());
    expect(result.current).toBe(false);
    act(() => setRecordingSession(() => {}));
    expect(result.current).toBe(true);
    act(() => setRecordingSession(null));
    expect(result.current).toBe(false);
  });

  it('stops the running recording, and does nothing without one', () => {
    stopRunningRecording();
    const stop = vi.fn();
    setRecordingSession(stop);
    stopRunningRecording();
    expect(stop).toHaveBeenCalledTimes(1);
  });
});
