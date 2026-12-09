/**
 * Global search client. GET /api/search?q= spans the CRM collections and the
 * original leads in one envelope:
 *   { results: { leads, companies, contacts, deals, tasks }, meta: { q, total } }
 * Each group carries at most five lightweight hits ({id, name, subtitle,
 * href}) so the results page can link straight through to the owning entity.
 */

import { apiErrorMessage, tenantAuthHeaders } from './ai';

export interface SearchHit {
  id: string;
  name: string;
  subtitle: string;
  href: string;
}

export interface SearchResults {
  leads: SearchHit[];
  companies: SearchHit[];
  contacts: SearchHit[];
  deals: SearchHit[];
  tasks: SearchHit[];
  total: number;
}

export class SearchApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'SearchApiError';
    this.status = status;
  }
}

export async function globalSearch(query: string): Promise<SearchResults> {
  const res = await fetch(`/api/search?q=${encodeURIComponent(query)}`, {
    headers: tenantAuthHeaders(),
  });
  if (!res.ok) {
    const body: unknown = await res.json().catch(() => null);

    throw new SearchApiError(res.status, apiErrorMessage(body, 'search_failed'));
  }

  const payload = (await res.json()) as { results?: SearchResults };

  return (
    payload.results ?? { leads: [], companies: [], contacts: [], deals: [], tasks: [], total: 0 }
  );
}
