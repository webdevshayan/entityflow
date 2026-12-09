/**
 * Leads API client (issue #5).
 *
 * Wire contract (as implemented by apps/api/leads — the server is the
 * authority; the dashboard's pagination was broken until this client
 * stopped inventing a wider envelope):
 *   GET /api/leads?page=<n>&limit=<n>
 *     -> 200 { data: Lead[], meta: { page, limit, total } }
 *
 * The client derives totalPages = ceil(total / limit) for the UI; a
 * zero-total collection still renders one (empty) page, never zero.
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
  /** The API does not ship a status field yet; the column renders a dash when absent. */
  status?: string;
  /** Present on the detail payload (GET /api/leads/{id}); optional on list rows. */
  notes?: string;
  created_at?: string;
}

/** Raw wire envelope returned by GET /api/leads. */
interface LeadsApiEnvelope {
  data: Lead[];
  meta: { page: number; limit: number; total: number };
}

/** UI envelope consumed by the dashboard; totalPages is derived, not sent. */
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

/** Authorization headers for tenant-scoped API calls (empty when logged out). */
export function tenantAuthHeaders(): Record<string, string> {
  const headers: Record<string, string> = {};
  const jwt = sessionStorage.getItem(JWT_STORAGE_KEY);
  if (jwt) {
    headers['Authorization'] = `Bearer ${jwt}`;
  }
  return headers;
}

export async function fetchLeads(page: number, pageSize = 10): Promise<LeadsEnvelope> {
  const res = await fetch(`/api/leads?page=${page}&limit=${pageSize}`, {
    method: 'GET',
    headers: tenantAuthHeaders(),
  });

  if (!res.ok) {
    throw new LeadsApiError(res.status, `Leads API failed with status ${res.status}`);
  }

  return toEnvelope((await res.json()) as LeadsApiEnvelope, pageSize);
}

/** Fetches one lead by id (GET /api/leads/{id}); unknown or foreign ids 404. */
export async function fetchLead(id: string): Promise<Lead> {
  const res = await fetch(`/api/leads/${encodeURIComponent(id)}`, {
    method: 'GET',
    headers: tenantAuthHeaders(),
  });

  if (!res.ok) {
    throw new LeadsApiError(res.status, `Leads API failed with status ${res.status}`);
  }

  return (await res.json()) as Lead;
}

/**
 * toEnvelope adapts the raw wire envelope to the UI envelope. The page size
 * the API echoes (meta.limit) wins when present — it is the clamped,
 * authoritative value — and totalPages comes from ceil(total / limit).
 */
function toEnvelope(raw: LeadsApiEnvelope, pageSize: number): LeadsEnvelope {
  const limit = raw.meta?.limit ?? pageSize;
  const total = raw.meta?.total ?? 0;
  const safeLimit = Math.max(1, limit);

  return {
    data: raw.data ?? [],
    page: raw.meta?.page ?? 1,
    pageSize: safeLimit,
    total,
    totalPages: Math.max(1, Math.ceil(total / safeLimit)),
  };
}
