// Chat API client (issue #12). Every request carries the BYOK key from #9's
// sessionStorage store via aiHeaders() — the header is simply absent when no
// key is saved, so the backend answers 401 byok_key_required instead of
// leaking anything. Replies arrive either as a streamed sequence of text
// chunks (a ReadableStream body, rendered progressively as chunks arrive) or,
// while the backend returns JSON, as a single {"reply"} payload; both shapes
// funnel through onDelta so the UI treats them identically.
import { aiHeaders, apiErrorMessage } from './ai';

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
    body: JSON.stringify({ message, history }),
  });
  if (!resp.ok) {
    const body: unknown = await resp.json();
    throw new Error(apiErrorMessage(body));
  }

  const stream = resp.body;
  if (stream !== null && typeof stream.getReader === 'function') {
    const reader = stream.getReader();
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

  const payload: unknown = await resp.json();
  const reply = (payload as { reply?: unknown }).reply;
  onDelta(typeof reply === 'string' ? reply : '');
}
