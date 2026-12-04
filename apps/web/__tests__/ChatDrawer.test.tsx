import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import ChatDrawer from '@/components/ChatDrawer';
import { BYOK_STORAGE_KEY } from '@/lib/byok';

/**
 * Test-first contract for issue #12 — Web Chat UI — restyled by issue #42 to
 * the `entityflow_ai_assistant` drawer: user vs assistant turns are styled
 * distinctly, sending appends an optimistic user message and POSTs /api/chat
 * with the BYOK header (X-LLM-API-Key) and the conversation history. While a
 * reply is pending a "thinking…" indicator shows and the input is disabled.
 * Streamed responses render chunk-by-chunk as they arrive and the final
 * message persists after the stream closes. Failures surface an alert with a
 * Retry action and mark the failed optimistic message instead of dropping it.
 * The drawer header carries the connection status dot driven by the saved
 * BYOK key.
 */

const TEST_KEY = 'sk-test-abc123';

type MockResponse = {
  ok: boolean;
  status: number;
  contentType: string;
  body: unknown;
  json: () => Promise<unknown>;
  headers: { get(name: string): string | null };
};

interface StreamController {
  enqueueText(text: string): void;
  close(): void;
}

function headerLookup(entries: Record<string, string>): MockResponse['headers'] {
  return { get: (name) => entries[name.toLowerCase()] ?? null };
}

// A REALISTIC JSON response: browsers always deliver a ReadableStream body
// (even for JSON), so the mock streams the JSON text and advertises the
// content-type — this is what pins the client's content-type branching.
function jsonResponse(body: unknown, ok = true, status = 200): MockResponse {
  const text = JSON.stringify(body);
  const encoder = new TextEncoder();
  const payload = new ReadableStream<Uint8Array>({
    start(c) {
      c.enqueue(encoder.encode(text));
      c.close();
    },
  });

  return {
    ok,
    status,
    contentType: 'application/json',
    body: payload,
    json: () => Promise.resolve(body),
    headers: headerLookup({ 'content-type': 'application/json' }),
  };
}

// A fetch mock whose response body is a real ReadableStream the test drives
// chunk-by-chunk, so progressive rendering is observable.
function mockStreamResponse(): { response: MockResponse; stream: StreamController } {
  let controller!: ReadableStreamDefaultController<Uint8Array>;
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      controller = c;
    },
  });
  const encoder = new TextEncoder();

  return {
    response: {
      ok: true,
      status: 200,
      contentType: 'text/plain',
      body,
      json: () => Promise.resolve({}),
      headers: headerLookup({ 'content-type': 'text/plain' }),
    },
    stream: {
      enqueueText(text) {
        controller.enqueue(encoder.encode(text));
      },
      close() {
        controller.close();
      },
    },
  };
}

function installFetch(handler: (url: string, init: RequestInit) => Promise<MockResponse>) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) =>
    handler(String(input), init ?? {}),
  );

  vi.stubGlobal('fetch', fetchMock);

  return fetchMock;
}

function calledWith(fetchMock: ReturnType<typeof vi.fn>, needle: string): [string, RequestInit] {
  // The LAST matching call — a multi-exchange conversation asserts on the
  // most recent request, not the first.
  const call = [...fetchMock.mock.calls].reverse().find((c) => String(c[0]).includes(needle));
  if (!call) {
    throw new Error(`no fetch call matching ${needle}`);
  }

  return [String(call[0]), call[1] as RequestInit];
}

function typeAndSend(message: string) {
  const input = screen.getByLabelText('Ask anything about your leads') as HTMLInputElement;
  fireEvent.change(input, { target: { value: message } });
  fireEvent.click(screen.getByRole('button', { name: /send query/i }));
}

beforeEach(() => {
  sessionStorage.clear();
  vi.stubGlobal('fetch', vi.fn());
  sessionStorage.setItem(BYOK_STORAGE_KEY, TEST_KEY);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('AI assistant drawer (issue #12 behavior, issue #42 chrome)', () => {
  it('renders the drawer with connection status driven by the saved BYOK key', () => {
    render(<ChatDrawer />);

    const drawer = screen.getByRole('complementary', { name: /ai assistant/i });
    expect(drawer).toBeTruthy();
    expect(screen.getByRole('button', { name: /close ai assistant/i })).toBeTruthy();
    expect(screen.getByText(/connected \(gemini\)/i)).toBeTruthy();
  });

  it('shows the not-connected status when no key is saved', () => {
    sessionStorage.clear();
    render(<ChatDrawer />);

    expect(screen.getByText(/api key required/i)).toBeTruthy();
  });

  it('renders the message list with distinct user vs assistant styling from state', async () => {
    const fetchMock = installFetch(async (url) => {
      if (url.includes('/api/chat')) {
        return jsonResponse({ reply: 'first answer' });
      }
      throw new Error(`unexpected fetch: ${url}`);
    });
    render(<ChatDrawer />);

    typeAndSend('first question');
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    await waitFor(() =>
      expect(screen.getByTestId('chat-assistant-text').textContent).toContain('first answer'),
    );

    const user = screen.getByTestId('chat-message-user');
    const assistant = screen.getByTestId('chat-message-assistant');
    expect(user.className).toContain('chat-message-user');
    expect(assistant.className).toContain('chat-message-assistant');
    expect(user.className).not.toEqual(assistant.className);
    expect(screen.getByTestId('chat-message-user').textContent).toContain('first question');
  });

  it('sending appends an optimistic user message and POSTs /api/chat with the BYOK header', async () => {
    // A pending fetch keeps the exchange in flight so the optimistic state is observable.
    const fetchMock = vi.fn(
      () => new Promise<MockResponse>(() => undefined),
    ) as unknown as ReturnType<typeof vi.fn>;
    vi.stubGlobal('fetch', fetchMock);
    render(<ChatDrawer />);

    typeAndSend('hello there');

    await waitFor(() => expect(screen.getAllByTestId('chat-message-user')).toHaveLength(1));
    expect(screen.getByTestId('chat-message-user').textContent).toContain('hello there');

    const [url, init] = calledWith(fetchMock, '/api/chat');
    expect(url).toBe('/api/chat');
    expect(init.method).toBe('POST');
    expect(init.headers).toMatchObject({ 'X-LLM-API-Key': TEST_KEY });
    expect(JSON.parse(String(init.body))).toEqual({ message: 'hello there', history: [] });
  });

  it('shows a thinking indicator and disables the input while a reply is pending', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() => new Promise<MockResponse>(() => undefined)),
    );
    render(<ChatDrawer />);

    typeAndSend('hello there');
    await waitFor(() => expect(screen.getByTestId('chat-thinking')).toBeTruthy());
    expect(screen.getByTestId('chat-thinking').textContent).toMatch(/thinking/i);

    const input = screen.getByLabelText('Ask anything about your leads') as HTMLInputElement;
    expect(input.disabled).toBe(true);
  });

  it('renders streamed chunks progressively and keeps the final message after the stream closes', async () => {
    const { response, stream } = mockStreamResponse();
    const fetchMock = vi.fn(async () => response) as unknown as ReturnType<typeof vi.fn>;
    vi.stubGlobal('fetch', fetchMock);
    render(<ChatDrawer />);

    typeAndSend('hello there');
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));

    stream.enqueueText('Hel');
    await waitFor(() =>
      expect(screen.getByTestId('chat-assistant-text').textContent).toContain('Hel'),
    );

    stream.enqueueText('lo there');
    stream.close();
    await waitFor(() =>
      expect(screen.getByTestId('chat-assistant-text').textContent).toContain('Hello there'),
    );

    // The final message persists and the pending state clears.
    expect(screen.queryByTestId('chat-thinking')).toBeNull();
    const input = screen.getByLabelText('Ask anything about your leads') as HTMLInputElement;
    expect(input.disabled).toBe(false);
    expect(screen.getByTestId('chat-assistant-text').textContent).toContain('Hello there');
  });

  it('renders a JSON {reply} response as chat text exactly once (no raw JSON in the bubble)', async () => {
    const fetchMock = installFetch(async (url) => {
      if (url.includes('/api/chat')) {
        return jsonResponse({ reply: 'plain reply' });
      }
      throw new Error(`unexpected fetch: ${url}`);
    });
    render(<ChatDrawer />);

    typeAndSend('hello there');
    await waitFor(() =>
      expect(screen.getByTestId('chat-assistant-text').textContent).toBe('plain reply'),
    );
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('shows a clean alert when a non-2xx response has a non-JSON body', async () => {
    installFetch(async (url) => {
      if (url.includes('/api/chat')) {
        const encoder = new TextEncoder();
        const html = new ReadableStream<Uint8Array>({
          start(c) {
            c.enqueue(encoder.encode('<html>502 Gateway</html>'));
            c.close();
          },
        });

        return {
          ok: false,
          status: 502,
          contentType: 'text/html',
          body: html,
          json: () => Promise.reject(new TypeError("Unexpected token '<'")),
          headers: headerLookup({ 'content-type': 'text/html' }),
        };
      }
      throw new Error(`unexpected fetch: ${url}`);
    });
    render(<ChatDrawer />);

    typeAndSend('hello there');

    await waitFor(() => expect(screen.getByRole('alert')).toBeTruthy());
    const alert = screen.getByRole('alert');
    expect(alert.textContent).not.toContain('Unexpected token');
    expect(alert.textContent).toContain('chat_failed');
    // The failed optimistic message is still marked, not dropped.
    expect(screen.getByTestId('chat-message-user').className).toContain('chat-message-failed');
  });

  it('on failure: alert with Retry action, optimistic message marked failed and kept', async () => {
    const fetchMock = installFetch(async (url) => {
      if (url.includes('/api/chat')) {
        return jsonResponse({ error: 'provider_unavailable' }, false, 502);
      }
      throw new Error(`unexpected fetch: ${url}`);
    });
    render(<ChatDrawer />);

    typeAndSend('hello there');
    await waitFor(() => expect(screen.getByRole('alert')).toBeTruthy());

    // The failed optimistic message is marked, not silently dropped.
    const user = screen.getByTestId('chat-message-user');
    expect(user.className).toContain('chat-message-failed');
    expect(screen.getAllByTestId('chat-message-user')).toHaveLength(1);
    expect(within(user).getByRole('button', { name: /retry/i })).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('Retry re-sends the failed message and recovers on success', async () => {
    let calls = 0;
    const fetchMock = installFetch(async (url) => {
      if (url.includes('/api/chat')) {
        calls += 1;
        if (calls === 1) {
          return jsonResponse({ error: 'provider_unavailable' }, false, 502);
        }

        return jsonResponse({ reply: 'recovered reply' });
      }
      throw new Error(`unexpected fetch: ${url}`);
    });
    render(<ChatDrawer />);

    typeAndSend('hello there');
    await waitFor(() => expect(screen.getByRole('alert')).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: /retry/i }));

    await waitFor(() =>
      expect(screen.getByTestId('chat-assistant-text').textContent).toContain('recovered reply'),
    );
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByTestId('chat-message-user').className).not.toContain('chat-message-failed');

    const [, init] = calledWith(fetchMock, '/api/chat');
    expect(JSON.parse(String(init.body)).message).toBe('hello there');
  });

  it('sends the conversation history in the request payload', async () => {
    let calls = 0;
    const fetchMock = installFetch(async (url) => {
      if (url.includes('/api/chat')) {
        calls += 1;
        if (calls === 1) {
          return jsonResponse({ reply: 'first answer' });
        }

        return new Promise<MockResponse>(() => undefined);
      }
      throw new Error(`unexpected fetch: ${url}`);
    });
    render(<ChatDrawer />);

    typeAndSend('first question');
    await waitFor(() =>
      expect(screen.getByTestId('chat-assistant-text').textContent).toContain('first answer'),
    );

    typeAndSend('second question');
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));

    const [, init] = calledWith(fetchMock, '/api/chat');
    const payload = JSON.parse(String(init.body)) as {
      message: string;
      history: Array<{ role: string; content: string }>;
    };
    expect(payload.message).toBe('second question');
    expect(payload.history).toEqual([
      { role: 'user', content: 'first question' },
      { role: 'assistant', content: 'first answer' },
    ]);
  });

  it('leaves the BYOK header absent when no key is saved', async () => {
    sessionStorage.clear();
    const fetchMock = vi.fn(
      () => new Promise<MockResponse>(() => undefined),
    ) as unknown as ReturnType<typeof vi.fn>;
    vi.stubGlobal('fetch', fetchMock);
    render(<ChatDrawer />);

    typeAndSend('hello there');
    await waitFor(() => expect(screen.getAllByTestId('chat-message-user')).toHaveLength(1));

    const [, init] = calledWith(fetchMock, '/api/chat');
    expect(init.headers).not.toHaveProperty('X-LLM-API-Key');
  });
});
