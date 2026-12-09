/**
 * CRM API client (Day-3 flagship): companies, contacts, deals, tasks,
 * activities feed, and global search.
 *
 * Wire contracts (the API is the authority — apps/api/{companies,contacts,
 * deals,tasks,activities,search}):
 *   GET  /api/companies?page&limit   -> 200 { data: Company[], meta }
 *   POST /api/companies              -> 201 Company
 *   GET  /api/contacts?company_id=   -> 200 { data: Contact[], meta }
 *   GET  /api/deals/board            -> 200 { board: {<stage>...}, total }
 *   PATCH /api/deals/{id} {stage}    -> 200 Deal (stage_entered_at re-stamped)
 *   GET  /api/tasks?status&kind      -> 200 { data: Task[], meta }
 *   PATCH /api/tasks/{id} {status}   -> 200 Task
 *   GET  /api/activities             -> 200 { data: Activity[], meta }
 *   GET  /api/search?q=              -> 200 { results: {...}, meta }
 *
 * Tenant scoping travels on the Authorization header via tenantAuthHeaders()
 * (lib/leads.ts). Every non-2xx throws CrmApiError with the status attached;
 * callers map statuses to user-facing copy — the client never invents data.
 */

import { tenantAuthHeaders } from '@/lib/leads';

export interface Company {
  id: string;
  name: string;
  domain: string;
  industry: string;
  size: string;
  notes: string;
  created_at: string;
  updated_at: string;
}

export interface Contact {
  id: string;
  name: string;
  email: string;
  title: string;
  company_id: string;
  notes: string;
  created_at: string;
  updated_at: string;
}

/** The closed stage list the board renders, in pipeline order. */
export const DEAL_STAGES = ['new', 'qualified', 'proposal', 'negotiation', 'won', 'lost'] as const;

export type DealStage = (typeof DEAL_STAGES)[number];

export interface Deal {
  id: string;
  title: string;
  company_id: string;
  contact_id: string;
  value_cents: number;
  currency: string;
  stage: string;
  stage_entered_at: string;
  notes: string;
  created_at: string;
  updated_at: string;
}

export interface Task {
  id: string;
  title: string;
  kind: string;
  status: string;
  due_at: string | null;
  entity_type: string;
  entity_id: string;
  notes: string;
  created_at: string;
  updated_at: string;
  completed_at: string | null;
}

export interface Activity {
  id: string;
  kind: string;
  message: string;
  entity_type: string;
  entity_id: string;
  created_at: string;
}

export interface Envelope<T> {
  data: T[];
  page: number;
  pageSize: number;
  total: number;
  totalPages: number;
}

export interface DealsBoard {
  board: Record<DealStage, Deal[]>;
  total: number;
}

export interface SearchResults {
  leads: Array<{ id: string; name: string; company: string; email: string }>;
  companies: Company[];
  contacts: Contact[];
  deals: Deal[];
  tasks: Task[];
}

export class CrmApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'CrmApiError';
    this.status = status;
  }
}

function authHeaders(json: boolean): Record<string, string> {
  const headers = tenantAuthHeaders();
  if (json) {
    headers['Content-Type'] = 'application/json';
  }

  return headers;
}

async function request<T>(url: string, init: RequestInit): Promise<T> {
  const res = await fetch(url, init);
  if (!res.ok) {
    throw new CrmApiError(res.status, `${url} failed with status ${res.status}`);
  }

  return (await res.json()) as T;
}

/** toEnvelope mirrors lib/leads.ts: the echoed meta.limit wins, totalPages derived. */
function toEnvelope<T>(
  raw: { data?: T[]; meta?: { page?: number; limit?: number; total?: number } },
  fallbackLimit: number,
): Envelope<T> {
  const limit = Math.max(1, raw.meta?.limit ?? fallbackLimit);
  const total = raw.meta?.total ?? 0;

  return {
    data: raw.data ?? [],
    page: raw.meta?.page ?? 1,
    pageSize: limit,
    total,
    totalPages: Math.max(1, Math.ceil(total / limit)),
  };
}

// ---------------------------------------------------------------- companies

export async function fetchCompanies(page = 1, pageSize = 25): Promise<Envelope<Company>> {
  const raw = await request<{
    data?: Company[];
    meta?: { page: number; limit: number; total: number };
  }>(`/api/companies?page=${page}&limit=${pageSize}`, {
    method: 'GET',
    headers: authHeaders(false),
  });

  return toEnvelope(raw, pageSize);
}

export async function createCompany(body: {
  name: string;
  domain: string;
  industry: string;
  size: string;
  notes: string;
}): Promise<Company> {
  return request('/api/companies', {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(body),
  });
}

// ----------------------------------------------------------------- contacts

export async function fetchContacts(
  page = 1,
  pageSize = 25,
  companyId?: string,
): Promise<Envelope<Contact>> {
  const suffix = companyId ? `&company_id=${encodeURIComponent(companyId)}` : '';
  const raw = await request<{
    data?: Contact[];
    meta?: { page: number; limit: number; total: number };
  }>(`/api/contacts?page=${page}&limit=${pageSize}${suffix}`, {
    method: 'GET',
    headers: authHeaders(false),
  });

  return toEnvelope(raw, pageSize);
}

export async function createContact(body: {
  name: string;
  email: string;
  title: string;
  company_id: string;
  notes: string;
}): Promise<Contact> {
  return request('/api/contacts', {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(body),
  });
}

// -------------------------------------------------------------------- deals

export async function fetchDealsBoard(): Promise<DealsBoard> {
  const raw = await request<{ board?: Record<string, Deal[]>; total?: number }>(
    '/api/deals/board',
    {
      method: 'GET',
      headers: authHeaders(false),
    },
  );

  // Every stage column always renders, empty or not — the kanban layout is
  // part of the contract, not something the API's data shape decides.
  const board = {} as Record<DealStage, Deal[]>;
  for (const stage of DEAL_STAGES) {
    board[stage] = raw.board?.[stage] ?? [];
  }

  return { board, total: raw.total ?? 0 };
}

export async function createDeal(body: {
  title: string;
  company_id: string;
  contact_id: string;
  value: string;
  stage: string;
  notes: string;
}): Promise<Deal> {
  // The form collects dollars; the wire carries integer cents. `value` is a
  // string so one malformed entry becomes a validation error, not a NaN.
  const cents = Math.round(Number.parseFloat(body.value || '0') * 100);

  return request('/api/deals', {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify({
      title: body.title,
      company_id: body.company_id,
      contact_id: body.contact_id,
      value_cents: Number.isFinite(cents) && cents >= 0 ? cents : 0,
      stage: body.stage,
      notes: body.notes,
    }),
  });
}

export async function patchDealStage(id: string, stage: DealStage): Promise<Deal> {
  return request(`/api/deals/${id}`, {
    method: 'PATCH',
    headers: authHeaders(true),
    body: JSON.stringify({ stage }),
  });
}

// -------------------------------------------------------------------- tasks

export async function fetchTasks(
  page = 1,
  pageSize = 25,
  filters: { status?: string; kind?: string; entity_id?: string; entity_type?: string } = {},
): Promise<Envelope<Task>> {
  const params = new URLSearchParams({ page: String(page), limit: String(pageSize) });
  if (filters.status) {
    params.set('status', filters.status);
  }
  if (filters.kind) {
    params.set('kind', filters.kind);
  }
  if (filters.entity_id) {
    params.set('entity_id', filters.entity_id);
  }
  if (filters.entity_type) {
    params.set('entity_type', filters.entity_type);
  }

  const raw = await request<{
    data?: Task[];
    meta?: { page: number; limit: number; total: number };
  }>(`/api/tasks?${params.toString()}`, { method: 'GET', headers: authHeaders(false) });

  return toEnvelope(raw, pageSize);
}

export async function createTask(body: {
  title: string;
  kind: string;
  due_at: string | null;
  entity_type: string;
  entity_id: string;
  notes: string;
}): Promise<Task> {
  return request('/api/tasks', {
    method: 'POST',
    headers: authHeaders(true),
    body: JSON.stringify(body),
  });
}

export async function patchTaskStatus(id: string, status: 'open' | 'done'): Promise<Task> {
  return request(`/api/tasks/${id}`, {
    method: 'PATCH',
    headers: authHeaders(true),
    body: JSON.stringify({ status }),
  });
}

// --------------------------------------------------------------- activities

export async function fetchActivities(page = 1, pageSize = 50): Promise<Envelope<Activity>> {
  const raw = await request<{
    data?: Activity[];
    meta?: { page: number; limit: number; total: number };
  }>(`/api/activities?page=${page}&limit=${pageSize}`, {
    method: 'GET',
    headers: authHeaders(false),
  });

  return toEnvelope(raw, pageSize);
}

// ------------------------------------------------------------------- search

export async function globalSearch(
  query: string,
): Promise<{ results: SearchResults; total: number }> {
  const raw = await request<{
    results?: Partial<SearchResults>;
    meta?: { query: string; total: number };
  }>(`/api/search?q=${encodeURIComponent(query)}`, { method: 'GET', headers: authHeaders(false) });

  return {
    results: {
      leads: raw.results?.leads ?? [],
      companies: raw.results?.companies ?? [],
      contacts: raw.results?.contacts ?? [],
      deals: raw.results?.deals ?? [],
      tasks: raw.results?.tasks ?? [],
    },
    total: raw.meta?.total ?? 0,
  };
}

// ------------------------------------------------------------------ helpers

/** formatMoney renders integer cents as a currency string; bad input renders a dash. */
export function formatMoney(cents: number | undefined, currency = 'USD'): string {
  if (cents === undefined || cents === null || !Number.isFinite(cents)) {
    return '—';
  }

  return new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency,
    maximumFractionDigits: 2,
  }).format(cents / 100);
}

/** daysSince parses an ISO timestamp and returns whole elapsed days (clamped >= 0). */
export function daysSince(iso: string | null | undefined, now = new Date()): number {
  if (!iso) {
    return 0;
  }
  const then = new Date(iso);
  if (Number.isNaN(then.getTime())) {
    return 0;
  }
  const days = Math.floor((now.getTime() - then.getTime()) / 86_400_000);

  return Math.max(0, days);
}

/** isOverdue reports whether an open task's due date is in the past. */
export function isOverdue(task: Pick<Task, 'due_at' | 'status'>, now = new Date()): boolean {
  if (task.status === 'done' || !task.due_at) {
    return false;
  }
  const due = new Date(task.due_at);

  return !Number.isNaN(due.getTime()) && due.getTime() < now.getTime();
}
