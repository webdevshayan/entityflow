'use client';

// AI assistant drawer (issue #12 logic, issue #42 chrome). The message list
// lives in state: user turns are appended optimistically, assistant turns
// stream in chunk-by-chunk through streamChat's onDelta. Failures mark the
// failed optimistic message (never dropped) and surface a Retry action that
// re-sends the same message with the same history. The BYOK key from #9
// reaches the API only as the X-LLM-API-Key header — see lib/chat.ts.
import { useEffect, useRef, useState } from 'react';

import { getLlmKey } from '@/lib/byok';
import { streamChat, type ChatTurn } from '@/lib/chat';
import { Icon } from '@/components/icons';

interface ChatMessage {
  id: number;
  role: 'user' | 'assistant';
  content: string;
  status: 'sent' | 'pending' | 'failed';
}

export default function ChatDrawer({ onClose }: { onClose?: () => void }) {
  const [entries, setEntries] = useState<ChatMessage[]>([]);
  const [draft, setDraft] = useState('');
  const [thinking, setThinking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const nextId = useRef(1);
  const assistantId = useRef<number | null>(null);

  // Read the BYOK key in an effect, not at render top level: getLlmKey
  // touches sessionStorage, which only exists client-side — keeping the
  // read out of the render body means a future SSR/prerender pass cannot
  // crash the drawer.
  const [connected, setConnected] = useState(false);
  useEffect(() => {
    setConnected(getLlmKey() !== null);
  }, []);

  // One assistant reply streams into a single turn: the first delta creates
  // it, every following delta appends to it.
  const handleDelta = (delta: string) => {
    if (assistantId.current === null) {
      const id = nextId.current++;
      assistantId.current = id;
      setEntries((prev) => [...prev, { id, role: 'assistant', content: delta, status: 'pending' }]);
    } else {
      const id = assistantId.current;
      setEntries((prev) =>
        prev.map((turn) => (turn.id === id ? { ...turn, content: turn.content + delta } : turn)),
      );
    }
  };

  const runExchange = (userMsg: ChatMessage, history: ChatTurn[]) => {
    setThinking(true);
    setError(null);
    setEntries((prev) =>
      prev.map((turn) => (turn.id === userMsg.id ? { ...turn, status: 'sent' } : turn)),
    );
    assistantId.current = null;

    streamChat(userMsg.content, history, handleDelta)
      .then(() => {
        setEntries((prev) =>
          prev.map((turn) =>
            turn.id === assistantId.current ? { ...turn, status: 'sent' } : turn,
          ),
        );
      })
      .catch((err: unknown) => {
        // Mark the failed optimistic message (and any partial reply) instead
        // of silently dropping them; the Retry action re-sends the exchange.
        const failedAssistantId = assistantId.current;
        setEntries((prev) =>
          prev.map((turn) =>
            turn.id === userMsg.id || turn.id === failedAssistantId
              ? { ...turn, status: 'failed' }
              : turn,
          ),
        );
        setError(err instanceof Error ? err.message : 'chat_failed');
      })
      .finally(() => {
        setThinking(false);
        assistantId.current = null;
      });
  };

  const handleSend = () => {
    const text = draft.trim();
    if (!text || thinking) {
      return;
    }
    const id = nextId.current++;
    const userMsg: ChatMessage = { id, role: 'user', content: text, status: 'pending' };
    setEntries((prev) => [...prev, userMsg]);
    setDraft('');
    const history: ChatTurn[] = entries
      .filter((turn) => turn.status !== 'failed')
      .map((turn) => ({ role: turn.role, content: turn.content }));
    runExchange(userMsg, history);
  };

  const handleRetry = (failedId: number) => {
    const failed = entries.find((turn) => turn.id === failedId);
    if (!failed || failed.role !== 'user' || thinking) {
      return;
    }
    // Drop the failed partial reply so the retried exchange streams into a
    // fresh assistant turn.
    setEntries((prev) => prev.filter((turn) => !(turn.role === 'assistant' && turn.id > failedId)));
    const history: ChatTurn[] = entries
      .filter((turn) => turn.id < failedId && turn.status !== 'failed')
      .map((turn) => ({ role: turn.role, content: turn.content }));
    runExchange(failed, history);
  };

  return (
    <aside
      aria-label="AI Assistant"
      className="w-full md:w-[400px] shrink-0 min-h-screen bg-light-surface border-l border-light-outline shadow-[0_4px_12px_rgba(0,0,0,0.08)] flex flex-col justify-between"
    >
      <header className="h-[64px] px-lg border-b border-light-outline flex items-center justify-between shrink-0">
        <div className="flex flex-col">
          <h2 className="font-headline text-headline-md text-light-on-surface">AI Assistant</h2>
          <div className="flex items-center gap-xs">
            <span
              aria-hidden="true"
              className={`w-2 h-2 rounded-full ${connected ? 'bg-success' : 'bg-error'}`}
            />
            <span className="font-label text-label-md text-light-on-surface-variant">
              {connected ? 'Connected (Gemini)' : 'API key required'}
            </span>
          </div>
        </div>
        <button
          type="button"
          aria-label="Close AI Assistant"
          onClick={() => onClose?.()}
          className="inline-flex items-center justify-center w-[32px] h-[32px] rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
        >
          <Icon name="close" className="w-[18px] h-[18px]" />
        </button>
      </header>

      {/* role=log + aria-live keeps assistive tech announcing streamed
          replies as chunks arrive; the author span labels each turn. */}
      <div
        role="log"
        aria-live="polite"
        aria-label="Message list"
        data-testid="chat-messages"
        className="flex-1 p-lg flex flex-col gap-lg overflow-y-auto"
      >
        {entries.map((turn) => (
          <div
            key={turn.id}
            data-testid={`chat-message-${turn.role}`}
            className={`chat-message chat-message-${turn.role}${
              turn.status === 'failed' ? ' chat-message-failed' : ''
            } flex ${turn.role === 'user' ? 'justify-end' : 'justify-start'}`}
          >
            <div
              className={`${
                turn.role === 'user'
                  ? 'max-w-[85%] bg-light-primary text-light-on-primary rounded px-md py-sm'
                  : 'w-full max-w-[92%] bg-light-surface-container text-light-on-surface rounded p-md flex flex-col gap-md'
              }`}
            >
              <span className="sr-only">{turn.role === 'user' ? 'You' : 'Assistant'}</span>
              <p
                className="font-body text-body-md"
                data-testid={turn.role === 'assistant' ? 'chat-assistant-text' : undefined}
              >
                {turn.content}
              </p>
              {turn.role === 'user' && turn.status === 'failed' ? (
                <button
                  type="button"
                  onClick={() => handleRetry(turn.id)}
                  className="self-start font-label text-label-md text-light-on-primary underline"
                >
                  Retry
                </button>
              ) : null}
            </div>
          </div>
        ))}
        {thinking ? (
          <p
            data-testid="chat-thinking"
            className="font-body text-body-sm text-light-on-surface-variant"
          >
            thinking…
          </p>
        ) : null}
      </div>

      <footer className="p-md border-t border-light-outline bg-light-surface shrink-0">
        {error ? (
          <p
            role="alert"
            data-testid="chat-error"
            className="font-body text-body-sm text-error pb-sm"
          >
            {error}
          </p>
        ) : null}
        <form
          onSubmit={(event) => {
            event.preventDefault();
            handleSend();
          }}
          className="flex items-center gap-sm"
        >
          <label htmlFor="chat-input" className="sr-only">
            Ask anything about your leads
          </label>
          <input
            id="chat-input"
            type="text"
            placeholder="Ask anything about your leads..."
            value={draft}
            onChange={(event) => setDraft(event.target.value)}
            disabled={thinking}
            className="h-[40px] flex-1 px-md rounded-sm bg-light-background text-light-on-surface placeholder:text-light-on-surface-variant border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change disabled:opacity-60"
          />
          <button
            type="submit"
            aria-label="Send query"
            disabled={thinking || draft.trim() === ''}
            className="inline-flex items-center justify-center w-[40px] h-[40px] shrink-0 rounded-sm bg-light-primary text-light-on-primary hover:opacity-90 disabled:opacity-40 transition-opacity duration-state-change"
          >
            <Icon name="arrow_upward" className="w-[18px] h-[18px]" />
          </button>
        </form>
      </footer>
    </aside>
  );
}
