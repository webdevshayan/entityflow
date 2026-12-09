/**
 * CRM API client — companies, contacts, deals (with the stage-move API) and
 * tasks/activities (with the per-entity activity feed). Wire contract
 * mirrors lib/leads.ts: every list returns { data, meta: { page, limit,
 * total } } and tenant scoping travels on the `Authorization: Bearer <jwt>`
 * header from sessionStorage (`ef_jwt`). This module only runs in the
 * browser (effects/handlers of client components), never during SSR.
 */

import { apiErrorMessage, tenantAuthHeaders } from './ai';

export interface Company {
  id: string;
  name: string;
  domain?: string;
  industry?: string;
  notes?: string;
  lead_id?: string;
  created_at: string;
}

export interface Contact {
  id: string;
  name: string;
  email?: string;
  phone?: string;
  title?: string;
  company_id?: string;
  lead_id?: string;
  created_at: string;
}

export const DEAL_STAGES = [
  'discovery',
  'qualified',
  'proposal',
  'negotiation',
  'won',
  'lost',
] as const;
export type DealStage = (typeof DEAL_STAGES)[number];

export const STAGE_LABELS: Record<DealStage, string> = {
  discovery: 'Discovery',
  qualified: 'Qualified',
  proposal: 'Proposal',
  negotiation: 'Negotiation',
  won: 'Won',
  lost: 'Lost',
};

export interface Deal {
  id: string;
  name: string;
  company_id?: string;
  contact_id?: string;
  value_cents: number;
  stage: DealStage;
  close_date?: string;
  stage_entered_at: string;
  created_at: string;
}

export const TASK_TYPES = ['call', 'email', 'note'] as const;
export type TaskType = (typeof TASK_TYPES)[number];

export const ENTITY_TYPES = ['lead', 'company', 'contact', 'deal'] as const;
export type EntityType = (typeof ENTITY_TYPES)[number];

export interface Task {
  id: string;
  type: TaskType;
  subject: string;
  notes?: string;
  due_date?: string;
  assigned_to?: string;
  status: 'open' | 'done';
  entity_type?: EntityType;
  entity_id?: string;
  created_at: string;
}

/** Shared list envelope returned by every CRM list route. */
export interface ListEnvelope<T> {
  data: T[];
  meta: { page: number; limit: number; total: number };
}

export class CrmApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'CrmApiError';
    this.status = status;
  }
}

/** Shared request helper: JSON in/out with the tenant JWT attached. */
async function request<T>(url: string, init: RequestInit = {}): Promise<T> {
  const res = await fetch(url, {
    ...init,
    headers: {
      'Content-Type': 'application/json',
      ...tenantAuthHeaders(),
      ...(init.headers ?? {}),
    },
  });
  if (!res.ok) {
    const body: unknown = await res.json().catch(() => null);

    throw new CrmApiError(res.status, apiErrorMessage(body, 'crm_request_failed'));
  }
  if (res.status === 204) {
    return undefined as T;
  }

  return (await res.json()) as T;
}

function pageQuery(page: number, pageSize: number): string {
  return `page=${page}&limit=${pageSize}`;
}

// --- Companies ---

export async function listCompanies(page = 1, pageSize = 50): Promise<ListEnvelope<Company>> {
  return request<ListEnvelope<Company>>(`/api/companies?${pageQuery(page, pageSize)}`);
}

export async function createCompany(
  body: Pick<Company, 'name'> & Partial<Company>,
): Promise<Company> {
  return request<Company>('/api/companies', { method: 'POST', body: JSON.stringify(body) });
}

export async function getCompany(id: string): Promise<Company> {
  return request<Company>(`/api/companies/${encodeURIComponent(id)}`);
}

export async function updateCompany(
  id: string,
  patch: Partial<Pick<Company, 'name' | 'domain' | 'industry' | 'notes'>>,
): Promise<Company> {
  return request<Company>(`/api/companies/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(patch),
  });
}

export async function deleteCompany(id: string): Promise<void> {
  await request<void>(`/api/companies/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

// --- Contacts ---

export async function listContacts(
  options: { page?: number; pageSize?: number; companyId?: string } = {},
): Promise<ListEnvelope<Contact>> {
  const params = new URLSearchParams(pageQuery(options.page ?? 1, options.pageSize ?? 50));
  if (options.companyId) {
    params.set('company_id', options.companyId);
  }

  return request<ListEnvelope<Contact>>(`/api/contacts?${params.toString()}`);
}

export async function createContact(
  body: Pick<Contact, 'name'> & Partial<Contact>,
): Promise<Contact> {
  return request<Contact>('/api/contacts', { method: 'POST', body: JSON.stringify(body) });
}

export async function getContact(id: string): Promise<Contact> {
  return request<Contact>(`/api/contacts/${encodeURIComponent(id)}`);
}

export async function updateContact(
  id: string,
  patch: Partial<Pick<Contact, 'name' | 'email' | 'phone' | 'title' | 'company_id'>>,
): Promise<Contact> {
  return request<Contact>(`/api/contacts/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(patch),
  });
}

export async function deleteContact(id: string): Promise<void> {
  await request<void>(`/api/contacts/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

// --- Deals ---

export async function listDeals(
  options: { page?: number; pageSize?: number; stage?: DealStage } = {},
): Promise<ListEnvelope<Deal>> {
  const params = new URLSearchParams(pageQuery(options.page ?? 1, options.pageSize ?? 100));
  if (options.stage) {
    params.set('stage', options.stage);
  }

  return request<ListEnvelope<Deal>>(`/api/deals?${params.toString()}`);
}

export async function createDeal(body: Pick<Deal, 'name'> & Partial<Deal>): Promise<Deal> {
  return request<Deal>('/api/deals', { method: 'POST', body: JSON.stringify(body) });
}

export async function getDeal(id: string): Promise<Deal> {
  return request<Deal>(`/api/deals/${encodeURIComponent(id)}`);
}

export async function updateDeal(id: string, patch: Partial<Deal>): Promise<Deal> {
  return request<Deal>(`/api/deals/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(patch),
  });
}

/** The stage-move API the kanban board drives. */
export async function moveDealStage(id: string, stage: DealStage): Promise<Deal> {
  return request<Deal>(`/api/deals/${encodeURIComponent(id)}/stage`, {
    method: 'PATCH',
    body: JSON.stringify({ stage }),
  });
}

export async function deleteDeal(id: string): Promise<void> {
  await request<void>(`/api/deals/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

// --- Tasks / activities ---

export interface TaskFilters {
  type?: TaskType;
  status?: 'open' | 'done';
  entity_type?: EntityType;
  entity_id?: string;
}

export async function listTasks(
  filters: TaskFilters & { page?: number; pageSize?: number } = {},
): Promise<ListEnvelope<Task>> {
  const params = new URLSearchParams(pageQuery(filters.page ?? 1, filters.pageSize ?? 100));
  if (filters.type) {
    params.set('type', filters.type);
  }
  if (filters.status) {
    params.set('status', filters.status);
  }
  if (filters.entity_type) {
    params.set('entity_type', filters.entity_type);
  }
  if (filters.entity_id) {
    params.set('entity_id', filters.entity_id);
  }

  return request<ListEnvelope<Task>>(`/api/tasks?${params.toString()}`);
}

export async function createTask(
  body: Pick<Task, 'type' | 'subject'> & Partial<Task>,
): Promise<Task> {
  return request<Task>('/api/tasks', { method: 'POST', body: JSON.stringify(body) });
}

export async function updateTask(id: string, patch: Partial<Task>): Promise<Task> {
  return request<Task>(`/api/tasks/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(patch),
  });
}

export async function deleteTask(id: string): Promise<void> {
  await request<void>(`/api/tasks/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

/** Formats a deal value in minor units for display. */
export function formatValue(cents: number): string {
  if (!Number.isFinite(cents)) {
    return '—';
  }

  return new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency: 'USD',
    maximumFractionDigits: cents % 100 === 0 ? 0 : 2,
  }).format(cents / 100);
}
