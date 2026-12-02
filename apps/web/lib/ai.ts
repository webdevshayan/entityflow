// AI API clients (issue #9). Every AI call attaches the user's BYOK key per
// request while one is saved; without a key the header is simply absent, so
// the backend answers 401 byok_key_required rather than leaking anything.
import { getLlmKey } from './byok';

export interface ResolveResponse {
  entities: Array<{ id: string; name: string; lead_ids: string[]; confidence: number }>;
}

export function aiHeaders(): Record<string, string> {
  const key = getLlmKey();

  return key === null ? {} : { 'X-LLM-API-Key': key };
}

export async function resolveLeads(leadIds: string[]): Promise<ResolveResponse> {
  const resp = await fetch('/api/resolve', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...aiHeaders() },
    body: JSON.stringify({ lead_ids: leadIds }),
  });
  const body: unknown = await resp.json();
  if (!resp.ok) {
    throw new Error(errorMessage(body));
  }

  return body as ResolveResponse;
}

function errorMessage(body: unknown): string {
  if (typeof body === 'object' && body !== null && 'error' in body) {
    return String((body as { error: unknown }).error);
  }

  return 'resolve_failed';
}
