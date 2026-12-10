import { createParser, type EventSourceMessage } from 'eventsource-parser';

const IDLE_MS = 45_000;

/** The detached chat wire uses complete SSE events, including named controls
 * and cursor IDs. The legacy stream keeps its existing line parser. */
export async function readTurnStream(
  body: ReadableStream<Uint8Array>,
  signal: AbortSignal,
  onFrame: (frame: EventSourceMessage) => 'done' | 'gap' | void,
): Promise<'done' | 'gap' | undefined> {
  const reader = body.getReader();
  let end: 'done' | 'gap' | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const cancel = () => { void reader.cancel().catch(() => {}); };
  const decoder = new TextDecoder();
  const parser = createParser({
    onEvent(frame) {
      if (!end && !signal.aborted) end = onFrame(frame) ?? undefined;
    },
  });
  signal.addEventListener('abort', cancel);
  try {
    while (!end && !signal.aborted) {
      timer = setTimeout(cancel, IDLE_MS);
      const { done, value } = await reader.read();
      clearTimeout(timer);
      if (done) break;
      parser.feed(decoder.decode(value, { stream: true }));
    }
    return end;
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', cancel);
    cancel();
    reader.releaseLock();
  }
}
