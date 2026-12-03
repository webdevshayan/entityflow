'use client';

// Chat panel (issue #12). The message list lives in state: user turns are
// appended optimistically, assistant turns stream in chunk-by-chunk through
// streamChat's onDelta. Failures mark the failed optimistic message (never
// dropped) and surface a Retry action that re-sends the same message with
// the same history. The BYOK key from #9 reaches the API only as the
// X-LLM-API-Key header — see lib/chat.ts.
import { useRef, useState } from 'react';

import { streamChat, type ChatTurn } from '../lib/chat';

interface ChatMessage {
  id: number;
  role: 'user' | 'assistant';
  content: string;
  status: 'sent' | 'pending' | 'failed';
}

export default function ChatPanel() {
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [draft, setDraft] = useState('');
  const [thinking, setThinking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const nextId = useRef(1);
  const assistantId = useRef<number | null>(null);

  // One assistant reply streams into a single turn: the first delta creates
  // it, every following delta appends to it.
  const handleDelta = (delta: string) => {
    if (assistantId.current === null) {
      const id = nextId.current++;
      assistantId.current = id;
      setMessages((prev) => [
        ...prev,
        { id, role: 'assistant', content: delta, status: 'pending' },
      ]);
    } else {
      const id = assistantId.current;
      setMessages((prev) =>
        prev.map((m) => (m.id === id ? { ...m, content: m.content + delta } : m)),
      );
    }
  };

  const runExchange = (userMsg: ChatMessage, history: ChatTurn[]) => {
    setThinking(true);
    setError(null);
    setMessages((prev) => prev.map((m) => (m.id === userMsg.id ? { ...m, status: 'sent' } : m)));
    assistantId.current = null;

    streamChat(userMsg.content, history, handleDelta)
      .then(() => {
        setMessages((prev) =>
          prev.map((m) => (m.id === assistantId.current ? { ...m, status: 'sent' } : m)),
        );
      })
      .catch((err: unknown) => {
        // Mark the failed optimistic message (and any partial reply) instead
        // of silently dropping them; the Retry action re-sends the exchange.
        const failedAssistantId = assistantId.current;
        setMessages((prev) =>
          prev.map((m) =>
            m.id === userMsg.id || m.id === failedAssistantId ? { ...m, status: 'failed' } : m,
          ),
        );
        setError(err instanceof Error ? err.message : 'chat_failed');
      })
      .finally(() => {
        setThinking(false);
      });
  };

  const handleSend = () => {
    const content = draft.trim();
    if (content === '' || thinking) {
      return;
    }
    const userMsg: ChatMessage = { id: nextId.current++, role: 'user', content, status: 'sent' };
    setMessages((prev) => [...prev, userMsg]);
    setDraft('');
    const history: ChatTurn[] = messages
      .filter((m) => m.status !== 'failed')
      .map((m) => ({ role: m.role, content: m.content }));
    runExchange(userMsg, history);
  };

  const handleRetry = (failedId: number) => {
    const failed = messages.find((m) => m.id === failedId);
    if (!failed || failed.role !== 'user' || thinking) {
      return;
    }
    // Drop the failed partial reply so the retried exchange streams into a
    // fresh assistant turn.
    setMessages((prev) => prev.filter((m) => !(m.role === 'assistant' && m.id > failedId)));
    const history: ChatTurn[] = messages
      .filter((m) => m.id < failedId && m.status !== 'failed')
      .map((m) => ({ role: m.role, content: m.content }));
    runExchange(failed, history);
  };

  return (
    <section aria-label="Chat" data-testid="chat-panel" aria-busy={thinking}>
      <h2>Chat</h2>
      {/* role=log + aria-live keeps assistive tech announcing streamed
          replies as chunks arrive; the author span labels each turn. */}
      <div role="log" aria-live="polite" aria-label="Message list" data-testid="chat-messages">
        {messages.map((m) => (
          <div
            key={m.id}
            data-testid={`chat-message-${m.role}`}
            className={`chat-message chat-message-${m.role}${
              m.status === 'failed' ? ' chat-message-failed' : ''
            }`}
          >
            <span className="chat-message-author">{m.role === 'user' ? 'You' : 'Assistant'}</span>
            <p
              className="chat-message-content"
              data-testid={m.role === 'assistant' ? 'chat-assistant-text' : undefined}
            >
              {m.content}
            </p>
            {m.role === 'user' && m.status === 'failed' ? (
              <button type="button" onClick={() => handleRetry(m.id)}>
                Retry
              </button>
            ) : null}
          </div>
        ))}
        {thinking ? <p data-testid="chat-thinking">thinking…</p> : null}
      </div>
      {error ? (
        <p role="alert" data-testid="chat-error">
          {error}
        </p>
      ) : null}
      <p>
        <label htmlFor="chat-input">Message</label>
        <br />
        <input
          id="chat-input"
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          disabled={thinking}
        />{' '}
        <button type="button" onClick={handleSend} disabled={thinking || draft.trim() === ''}>
          Send
        </button>
      </p>
    </section>
  );
}
