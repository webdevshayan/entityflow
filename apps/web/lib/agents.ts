/**
 * Agent layer client (Day-3 flagship): trigger deterministic agents and read
 * the run log.
 *
 * Wire contracts (apps/api/agents):
 *   POST /api/agent/run {kind, params?} -> 200 { run: AgentRun, results: AgentResults }
 *   GET  /api/agent/runs?page&limit     -> 200 { data: AgentRun[], meta }
 *
 * The agents are deterministic (no LLM, no server-side keys): lead scoring,
 * next-best-action, deal risk, auto-task generation, and the stalled-deal
 * automation rule. Every dispatch is logged server-side.
 */

import { tenantAuthHeaders } from '@/lib/leads';

export const AGENT_KINDS = [
  'lead_scoring',
  'next_best_action',
  'deal_risk',
  'auto_task',
  'automation_rules',
] as const;

export type AgentKind = (typeof AGENT_KINDS)[number];

export interface AgentRun {
  id: string;
  agent: string;
  input_summary: string;
  output: string;
  confidence: number;
  created_at: string;
}

export interface LeadScore {
  lead_id: string;
  name: string;
  score: number;
  reasons: string[];
  confidence: number;
}

export interface DealRiskItem {
  deal_id: string;
  title: string;
  stage: string;
  days_in_stage: number;
  risk: 'high' | 'medium' | 'low';
  reasons: string[];
  confidence: number;
}

export interface Suggestion {
  entity_type: string;
  entity_id: string;
  entity_title: string;
  action: string;
  reasons: string[];
  confidence: number;
}

export interface CreatedTask {
  id: string;
  title: string;
  entity_id: string;
  status: string;
  due_at: string | null;
}

export class AgentApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'AgentApiError';
    this.status = status;
  }
}

export type AgentResults = {
  lead_scoring?: LeadScore[];
  next_best_action?: Suggestion[];
  deal_risk?: DealRiskItem[];
  auto_task?: CreatedTask[];
  automation_rules?: CreatedTask[];
};

export async function runAgent(
  kind: AgentKind,
  params: { stall_days?: number } = {},
): Promise<{ run: AgentRun; results: AgentResults }> {
  const res = await fetch('/api/agent/run', {
    method: 'POST',
    headers: { ...tenantAuthHeaders(), 'Content-Type': 'application/json' },
    body: JSON.stringify({ kind, ...(params.stall_days ? { params } : {}) }),
  });
  if (!res.ok) {
    throw new AgentApiError(res.status, `agent run failed with status ${res.status}`);
  }

  return (await res.json()) as { run: AgentRun; results: AgentResults };
}

export async function fetchAgentRuns(
  page = 1,
  pageSize = 25,
): Promise<{
  data: AgentRun[];
  page: number;
  pageSize: number;
  total: number;
  totalPages: number;
}> {
  const res = await fetch(`/api/agent/runs?page=${page}&limit=${pageSize}`, {
    method: 'GET',
    headers: tenantAuthHeaders(),
  });
  if (!res.ok) {
    throw new AgentApiError(res.status, `agent runs failed with status ${res.status}`);
  }
  const raw = (await res.json()) as {
    data?: AgentRun[];
    meta?: { page: number; limit: number; total: number };
  };
  const limit = Math.max(1, raw.meta?.limit ?? pageSize);
  const total = raw.meta?.total ?? 0;

  return {
    data: raw.data ?? [],
    page: raw.meta?.page ?? 1,
    pageSize: limit,
    total,
    totalPages: Math.max(1, Math.ceil(total / limit)),
  };
}

/** parseRunOutput decodes a run's stored output JSON; a corrupt row yields null (never throws). */
export function parseRunOutput<T>(run: AgentRun | null | undefined): T | null {
  if (!run?.output) {
    return null;
  }
  try {
    return JSON.parse(run.output) as T;
  } catch {
    return null;
  }
}
