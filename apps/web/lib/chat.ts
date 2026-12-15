// Chat API client (issue #12, review fix on PR #31). Every request carries
// the tenant JWT and BYOK headers from aiHeaders() (#9 store + #28 review
// fix). Replies are dispatched on the response's content-type — the only
// reliable discriminator, because in a real browser resp.body is ALWAYS a
// ReadableStream, even for JSON:
//   application/json -> parse the {"reply"} envelope once, feed it through
//                        onDelta as a single chunk (today's #11 backend);
//   anything else    -> stream the body chunk-by-chunk as text deltas.
// Non-2xx envelopes that fail to parse as JSON (e.g. a proxy's HTML error
// page) surface the clean chat_failed message instead of a parse crash.
import { aiHeaders, apiErrorMessage } from './ai';
import { getLlmModel } from './byok';

export interface ChatTurn {
  role: 'user' | 'assistant';
  content: string;
}

export async function streamChat(
  message: string,
  history: ChatTurn[],
  onDelta: (text: string) => void,
): Promise<void> {
  const resp = await fetch('/api/chat', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...aiHeaders() },
    body: JSON.stringify({
      message,
      history,
      // Free-model pick rides the body (issue #70); empty pick = backend default.
      ...(getLlmModel() ? { model: getLlmModel() } : {}),
    }),
  });
  if (!resp.ok) {
    let body: unknown = null;
    try {
      body = await resp.json();
    } catch {
      body = null;
    }
    throw new Error(apiErrorMessage(body, 'chat_failed'));
  }

  if ((resp.headers.get('content-type') ?? '').includes('application/json')) {
    const payload: unknown = await resp.json();
    const reply = (payload as { reply?: unknown }).reply;
    onDelta(typeof reply === 'string' ? reply : '');
    return;
  }

  const stream = resp.body;
  const reader = stream?.getReader();
  if (!reader) {
    return;
  }
  const decoder = new TextDecoder();
  for (;;) {
    const { done, value } = await reader.read();
    if (done) {
      return;
    }
    const delta = decoder.decode(value, { stream: true });
    if (delta) {
      onDelta(delta);
    }
  }
}
