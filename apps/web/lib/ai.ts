// AI API clients (issue #9, review fix on PR #28). Every AI call carries two
// per-request headers: the tenant JWT (Authorization: Bearer <jwt> from
// sessionStorage "ef_jwt" — the same store lib/leads.ts uses on the leads
// chain, since every AI endpoint sits behind auth.RequireAuth) and the user's
// BYOK key (X-LLM-API-Key) while one is saved; either header is simply
// absent when its credential is missing, so the backend answers
// 401 invalid_token / byok_key_required rather than leaking anything.
import { getLlmKey, getLlmModel } from './byok';

export const JWT_STORAGE_KEY = 'ef_jwt';

export interface ResolveResponse {
  entities: Array<{ id: string; name: string; lead_ids: string[]; confidence: number }>;
}

// Authorization headers for tenant-scoped calls (empty when logged out).
// Mirrors lib/leads.ts tenantAuthHeaders(); on chain reunification the two
// collapse into this one helper.
export function tenantAuthHeaders(): Record<string, string> {
  const headers: Record<string, string> = {};
  const jwt = sessionStorage.getItem(JWT_STORAGE_KEY);
  if (jwt) {
    headers.Authorization = `Bearer ${jwt}`;
  }

  return headers;
}

export function aiHeaders(): Record<string, string> {
  const key = getLlmKey();

  return {
    ...tenantAuthHeaders(),
    ...(key === null ? {} : { 'X-LLM-API-Key': key }),
  };
}


// The caller's saved free-model pick ('' when unset — the backend then uses
// its free-router default, issue #70).
function modelHeader(): string {
  return getLlmModel() ?? '';
}

export interface FreeModel {
  id: string;
  name: string;
  context_length: number;
}

export interface FreeModelCatalog {
  models: FreeModel[];
  default: string;
}

// GET /api/ai/models — the gateway's free chat models for the selector
// (issue #70). Auth-protected like every AI route; the BYOK key is not
// needed to list models, only to spend against them.
export async function fetchFreeModels(): Promise<FreeModelCatalog> {
  const resp = await fetch('/api/ai/models', {
    headers: { ...tenantAuthHeaders() },
  });
  const body: unknown = await resp.json();
  if (!resp.ok) {
    throw new Error(apiErrorMessage(body, 'models_failed'));
  }

  return body as FreeModelCatalog;
}

export async function resolveLeads(leadIds: string[]): Promise<ResolveResponse> {
  const resp = await fetch('/api/resolve', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...aiHeaders() },
    body: JSON.stringify({ lead_ids: leadIds, ...(modelHeader() ? { model: modelHeader() } : {}) }),
  });
  const body: unknown = await resp.json();
  if (!resp.ok) {
    throw new Error(apiErrorMessage(body));
  }

  return body as ResolveResponse;
}

// Shared mapping of a non-2xx API envelope to a user-safe message. Exported
// for the other lib clients (lib/resolve.ts).
export function apiErrorMessage(body: unknown, fallback = 'resolve_failed'): string {
  if (typeof body === 'object' && body !== null && 'error' in body) {
    return String((body as { error: unknown }).error);
  }

  return fallback;
}
