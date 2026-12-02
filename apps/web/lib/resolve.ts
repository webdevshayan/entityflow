// Client for the resolve suggestions surface (issue #10). Every call
// carries the BYOK header from #9's store via aiHeaders(). Merges and
// dismisses happen only when invoked from a user action — nothing here
// fires on its own.
import { aiHeaders } from './ai';

export interface Suggestion {
  id: string;
  name: string;
  confidence: number;
  leads: Array<{ id: string; name: string }>;
}

async function resolveFetch(url: string, init: RequestInit): Promise<unknown> {
  const resp = await fetch(url, init);
  const body: unknown = await resp.json();
  if (!resp.ok) {
    const message =
      typeof body === 'object' && body !== null && 'error' in body
        ? String((body as { error: unknown }).error)
        : 'resolve_request_failed';
    throw new Error(message);
  }

  return body;
}

export async function fetchSuggestions(): Promise<Suggestion[]> {
  const body = (await resolveFetch('/api/resolve/suggestions', { headers: aiHeaders() })) as {
    suggestions: Suggestion[];
  };

  return body.suggestions;
}

export async function mergeSuggestion(id: string): Promise<void> {
  await resolveFetch(`/api/resolve/suggestions/${id}/merge`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...aiHeaders() },
  });
}

export async function dismissSuggestion(id: string): Promise<void> {
  await resolveFetch(`/api/resolve/suggestions/${id}/dismiss`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...aiHeaders() },
  });
}
