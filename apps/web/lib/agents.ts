/**
 * Agents API client. The agents are deterministic server-side rule engines
 * (no external AI calls, no keys — BYOK chat stays a separate surface):
 *   POST /api/agent/run        {agent, entity_type?, entity_id?} -> run
 *   GET  /api/agent/runs       -> { data: AgentRun[], meta } (newest first)
 * Every run is persisted with the agent name, an input summary, the output
 * JSON, and a confidence in [0,1]. Tenant scoping travels on the
 * `Authorization: Bearer <jwt>` header, same as every other client.
 */

import { apiErrorMessage, tenantAuthHeaders } from './ai';

export type AgentName = 'lead-score' | 'next-best-action' | 'deal-risk' | 'auto-task';

export interface AgentMeta {
  name: AgentName;
  title: string;
  description: string;
  /** Per-entity agents require entity_type + entity_id on the run. */
  requiresEntity: boolean;
}

/** The registry the /agents panel renders, mirroring the API's Agents list. */
export const AGENTS: AgentMeta[] = [
  {
    name: 'lead-score',
    title: 'Lead Score',
    description:
      'Scores every lead from stored data: recency of the last touch plus engagement signals (email, company, notes). Tiers: hot, warm, cold.',
    requiresEntity: false,
  },
  {
    name: 'next-best-action',
    title: 'Next Best Action',
    description:
      'Rule-based follow-up suggestions for one entity — open follow-ups, quiet records, missing contact data — with rationales and priorities.',
    requiresEntity: true,
  },
  {
    name: 'deal-risk',
    title: 'Deal Risk',
    description:
      'Scans open deals for stalled stages (per-stage timers), passed close dates, and high-value deals with no activities.',
    requiresEntity: false,
  },
  {
    name: 'auto-task',
    title: 'Auto Task',
    description:
      'Automation rules that create follow-up tasks: idle deals get follow-ups, bare leads get intro calls, overdue tasks get chased. Idempotent per run.',
    requiresEntity: false,
  },
];

export interface AgentRun {
  id: string;
  agent: AgentName;
  input_summary: string;
  output: unknown;
  confidence: number;
  created_at: string;
}

export interface RunListEnvelope {
  data: AgentRun[];
  meta: { page: number; limit: number; total: number };
}

export class AgentApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'AgentApiError';
    this.status = status;
  }
}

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

    throw new AgentApiError(res.status, apiErrorMessage(body, 'agent_request_failed'));
  }

  return (await res.json()) as T;
}

export async function runAgent(
  agent: AgentName,
  entityType?: string,
  entityId?: string,
): Promise<AgentRun> {
  return request<AgentRun>('/api/agent/run', {
    method: 'POST',
    body: JSON.stringify({
      agent,
      ...(entityType && entityId ? { entity_type: entityType, entity_id: entityId } : {}),
    }),
  });
}

export async function fetchAgentRuns(page = 1, pageSize = 25): Promise<RunListEnvelope> {
  return request<RunListEnvelope>(`/api/agent/runs?page=${page}&limit=${pageSize}`);
}

/** Structural shape of the lead-score output, for rendering. */
export interface LeadScoreOutput {
  scores: Array<{ lead_id: string; name: string; score: number; tier: string; reasons: string[] }>;
  summary: { hot: number; warm: number; cold: number; scored: number };
}

/** Structural shape of the next-best-action output, for rendering. */
export interface NextBestActionOutput {
  entity_type: string;
  entity_id: string;
  actions: Array<{ action: string; rationale: string; priority: number }>;
}

/** Structural shape of the deal-risk output, for rendering. */
export interface DealRiskOutput {
  risks: Array<{
    deal_id: string;
    name: string;
    stage: string;
    idle_days: number;
    threshold_days: number;
    risk_level: string;
    reasons: string[];
  }>;
  summary: { reviewed: number; at_risk: number; high: number };
}

/** Structural shape of the auto-task output, for rendering. */
export interface AutoTaskOutput {
  created: Array<{ id: string; type: string; subject: string; due_date?: string }>;
  triggers: Record<string, number>;
  skipped_existing: number;
}
