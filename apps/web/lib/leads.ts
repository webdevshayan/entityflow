/**
 * Leads API client (issue #5).
 *
 * Contract:
 *   GET /api/leads?page=<n>&pageSize=<n>
 *     -> 200 { data: Lead[], page, pageSize, total, totalPages }
 *
 * Tenant scoping travels on the `Authorization: Bearer <jwt>` header. The JWT
 * lives in sessionStorage under `ef_jwt` (see ARCHITECTURE.md section 8 —
 * deliberate trade-off: sessionStorage clears on tab close; never localStorage,
 * never cookies). This module only ever runs in the browser (effects/handlers
 * of client components), never during SSR.
 */
export const JWT_STORAGE_KEY = 'ef_jwt';

export interface Lead {
  id: string;
  name: string;
  company: string;
  email: string;
  status: string;
}

export interface LeadsEnvelope {
  data: Lead[];
  page: number;
  pageSize: number;
  total: number;
  totalPages: number;
}

export class LeadsApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'LeadsApiError';
    this.status = status;
  }
}

export async function fetchLeads(page: number, pageSize = 10): Promise<LeadsEnvelope> {
  const headers: Record<string, string> = {};
  const jwt = sessionStorage.getItem(JWT_STORAGE_KEY);
  if (jwt) {
    headers['Authorization'] = `Bearer ${jwt}`;
  }

  const res = await fetch(`/api/leads?page=${page}&pageSize=${pageSize}`, {
    method: 'GET',
    headers,
  });

  if (!res.ok) {
    throw new LeadsApiError(res.status, `Leads API failed with status ${res.status}`);
  }

  return (await res.json()) as LeadsEnvelope;
}
