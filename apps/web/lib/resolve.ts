/**
 * Resolve-suggestions client (issue #42, closing the #39 UI gap). Talks to
 * the surface merged in #41:
 *   GET  /api/resolve/suggestions               -> {suggestions: [...]}
 *   POST /api/resolve/suggestions/{id}/merge    -> {status: "merged"}
 *   POST /api/resolve/suggestions/{id}/dismiss  -> {status: "dismissed"}
 * Every call carries the tenant JWT (Authorization: Bearer <jwt>) from the
 * shared sessionStorage store. Merge only marks the suggestion merged — the
 * handler is a SetStatus transition and neither mutates nor deletes leads
 * (canonical resolution is applied downstream, with the first record
 * canonical); dismiss retires the suggestion without touching leads. Lead
 * rows are enriched by the review view through GET /api/leads/{id} so the
 * split view can compare fields.
 */
import { apiErrorMessage, tenantAuthHeaders } from './ai';

export interface SuggestionLead {
  id: string;
  name: string;
}

export interface Suggestion {
  id: string;
  name: string;
  confidence: number;
  leads: SuggestionLead[];
}

/** Full record fetched from the leads API to power the field comparison. */
export interface LeadRecord {
  id: string;
  name: string;
  company: string;
  email: string;
}

export async function fetchSuggestions(): Promise<Suggestion[]> {
  const res = await fetch('/api/resolve/suggestions', {
    method: 'GET',
    headers: tenantAuthHeaders(),
  });
  const body: unknown = await res.json().catch(() => null);
  if (!res.ok) {
    throw new Error(apiErrorMessage(body, 'resolve_failed'));
  }

  return (body as { suggestions?: Suggestion[] }).suggestions ?? [];
}

export async function fetchLead(id: string): Promise<LeadRecord> {
  const res = await fetch(`/api/leads/${encodeURIComponent(id)}`, {
    method: 'GET',
    headers: tenantAuthHeaders(),
  });
  const body: unknown = await res.json().catch(() => null);
  if (!res.ok) {
    throw new Error(apiErrorMessage(body, 'resolve_failed'));
  }

  return body as LeadRecord;
}

export async function mergeSuggestion(id: string): Promise<void> {
  const res = await fetch(`/api/resolve/suggestions/${encodeURIComponent(id)}/merge`, {
    method: 'POST',
    headers: tenantAuthHeaders(),
  });
  if (!res.ok) {
    const body: unknown = await res.json().catch(() => null);
    throw new Error(apiErrorMessage(body, 'resolve_failed'));
  }
}

export async function dismissSuggestion(id: string): Promise<void> {
  const res = await fetch(`/api/resolve/suggestions/${encodeURIComponent(id)}/dismiss`, {
    method: 'POST',
    headers: tenantAuthHeaders(),
  });
  if (!res.ok) {
    const body: unknown = await res.json().catch(() => null);
    throw new Error(apiErrorMessage(body, 'resolve_failed'));
  }
}
