'use client';

import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import {
  AGENTS,
  fetchAgentRuns,
  runAgent,
  type AgentMeta,
  type AgentName,
  type AgentRun,
  type AutoTaskOutput,
  type DealRiskOutput,
  type LeadScoreOutput,
  type NextBestActionOutput,
} from '@/lib/agents';
import { fetchLeads } from '@/lib/leads';
import { listCompanies, listContacts, listDeals } from '@/lib/crm';

import { primaryButtonClass } from '@/components/Modal';
import { Icon } from '@/components/icons';

/**
 * The agents workspace. Every agent here is a deterministic server-side rule
 * engine — no external AI calls, no keys — triggered through POST
 * /api/agent/run, with every execution persisted in the run log served by
 * GET /api/agent/runs. The panel renders the agent registry as cards and the
 * newest outputs as a suggestion feed. The run log (issue #63) is a day-
 * grouped timeline with per-agent and free-text filters, a 30-second
 * background refresh that pauses on hidden tabs and never remounts the
 * loading skeleton, and dedicated empty states for both the untouched log
 * and an over-filtered one.
 */

interface EntityOption {
  type: 'lead' | 'company' | 'contact' | 'deal';
  label: string;
  id: string;
}

const whenFormat = new Intl.DateTimeFormat('en-US', {
  month: 'short',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
});

function formatWhen(iso: string): string {
  const when = new Date(iso);

  return Number.isNaN(when.getTime()) ? iso : whenFormat.format(when);
}

function formatConfidence(confidence: number): string {
  if (!Number.isFinite(confidence)) {
    return '—';
  }

  return `${Math.round(confidence * 100)}%`;
}

/** Narrow an unknown run output into the shape one agent emits. */
function asOutput<T>(output: unknown): T | null {
  if (typeof output === 'object' && output !== null) {
    return output as T;
  }

  return null;
}

const AUTO_REFRESH_MS = 30_000;

const refreshedFormat = new Intl.DateTimeFormat('en-US', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
});

const dayFormat = new Intl.DateTimeFormat('en-US', {
  month: 'short',
  day: 'numeric',
  year: 'numeric',
});

const AGENT_FILTER_OPTIONS: Array<{ value: 'all' | AgentName; label: string }> = [
  { value: 'all', label: 'All agents' },
  ...AGENTS.map((agent) => ({ value: agent.name, label: agent.title })),
];

const filterControlClass =
  'h-[36px] w-full px-sm rounded-sm bg-light-surface text-light-on-surface border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary transition-colors duration-state-change';

const secondaryButtonClass =
  'inline-flex items-center gap-xs h-[36px] px-md rounded-sm border border-light-outline bg-light-surface text-light-on-surface font-label text-label-md transition-colors duration-state-change hover:bg-light-surface-container';

/** Stable per-local-day bucket key for timeline grouping. */
function dayKey(iso: string): string {
  const when = new Date(iso);

  return Number.isNaN(when.getTime()) ? iso : when.toDateString();
}

/** Human label for a timeline day bucket: Today, Yesterday, or the date. */
function dayLabel(iso: string): string {
  const when = new Date(iso);

  if (Number.isNaN(when.getTime())) {
    return iso;
  }

  const now = new Date();
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const startOfThatDay = new Date(when.getFullYear(), when.getMonth(), when.getDate()).getTime();
  const oneDayMs = 24 * 60 * 60 * 1000;

  if (startOfThatDay === startOfToday) {
    return 'Today';
  }
  if (startOfThatDay === startOfToday - oneDayMs) {
    return 'Yesterday';
  }

  return dayFormat.format(when);
}

/** Renders one run's output as human-readable suggestions, per agent shape. */
export function RunOutput({ run }: { run: AgentRun }) {
  if (run.agent === 'lead-score') {
    const output = asOutput<LeadScoreOutput>(run.output);
    if (!output?.summary) {
      return null;
    }

    return (
      <div className="flex flex-col gap-sm">
        <p className="font-body text-body-sm text-light-on-surface-variant">
          Scored {output.summary.scored} leads — {output.summary.hot} hot, {output.summary.warm}{' '}
          warm, {output.summary.cold} cold.
        </p>
        <ul className="flex flex-col divide-y divide-light-outline">
          {(output.scores ?? []).slice(0, 5).map((score) => (
            <li key={score.lead_id} className="flex items-center justify-between gap-sm py-sm">
              <span className="font-body text-body-md text-light-on-surface truncate min-w-0">
                {score.name} — {score.reasons.join('; ')}
              </span>
              <span
                className={`shrink-0 inline-flex items-center px-sm py-xs rounded-full font-label text-label-md ${
                  score.tier === 'hot'
                    ? 'bg-error-container text-on-error-container'
                    : score.tier === 'warm'
                      ? 'bg-warning-container text-on-warning-container'
                      : 'bg-light-surface-container text-light-on-surface'
                }`}
              >
                {score.tier} {score.score}
              </span>
            </li>
          ))}
        </ul>
      </div>
    );
  }

  if (run.agent === 'next-best-action') {
    const output = asOutput<NextBestActionOutput>(run.output);
    if (!output?.actions) {
      return null;
    }

    return (
      <ul className="flex flex-col divide-y divide-light-outline">
        {output.actions.map((action, index) => (
          <li key={index} className="flex flex-col gap-xs py-sm">
            <p className="font-label text-label-lg text-light-on-surface">
              {action.action}
              <span className="font-label text-label-md text-light-on-surface-variant ml-sm">
                priority {action.priority}
              </span>
            </p>
            <p className="font-body text-body-sm text-light-on-surface-variant">
              {action.rationale}
            </p>
          </li>
        ))}
        {output.actions.length === 0 && (
          <li className="py-sm font-body text-body-sm text-light-on-surface-variant">
            No actions suggested — this record looks healthy.
          </li>
        )}
      </ul>
    );
  }

  if (run.agent === 'deal-risk') {
    const output = asOutput<DealRiskOutput>(run.output);
    if (!output?.summary) {
      return null;
    }

    return (
      <div className="flex flex-col gap-sm">
        <p className="font-body text-body-sm text-light-on-surface-variant">
          Reviewed {output.summary.reviewed} open deals — {output.summary.at_risk} at risk (
          {output.summary.high} high).
        </p>
        <ul className="flex flex-col divide-y divide-light-outline">
          {(output.risks ?? []).slice(0, 5).map((risk) => (
            <li key={risk.deal_id} className="flex items-center justify-between gap-sm py-sm">
              <span className="font-body text-body-md text-light-on-surface truncate min-w-0">
                {risk.name} — {risk.reasons.join('; ')}
              </span>
              <span
                className={`shrink-0 inline-flex items-center px-sm py-xs rounded-full font-label text-label-md ${
                  risk.risk_level === 'high'
                    ? 'bg-error-container text-on-error-container'
                    : 'bg-warning-container text-on-warning-container'
                }`}
              >
                {risk.risk_level} · {risk.idle_days}d idle
              </span>
            </li>
          ))}
        </ul>
      </div>
    );
  }

  if (run.agent === 'auto-task') {
    const output = asOutput<AutoTaskOutput>(run.output);
    if (!output) {
      return null;
    }

    return (
      <div className="flex flex-col gap-sm">
        <p className="font-body text-body-sm text-light-on-surface-variant">
          Created {output.created.length} follow-up task{output.created.length === 1 ? '' : 's'} (
          {output.skipped_existing} skipped as already present).
        </p>
        <ul className="flex flex-col divide-y divide-light-outline">
          {output.created.slice(0, 5).map((task) => (
            <li key={task.id} className="flex items-center justify-between gap-sm py-sm">
              <span className="font-body text-body-md text-light-on-surface truncate min-w-0">
                <span className="font-label text-label-md text-light-on-surface-variant mr-sm uppercase">
                  {task.type}
                </span>
                {task.subject}
              </span>
              <span className="shrink-0 font-body text-body-sm text-light-on-surface-variant">
                {task.due_date ? `due ${task.due_date}` : 'no due date'}
              </span>
            </li>
          ))}
        </ul>
      </div>
    );
  }

  return null;
}

/** One agent card: description plus its trigger (with entity picker when required). */
function AgentCard({
  agent,
  entityOptions,
  entityType,
  entityId,
  onEntityTypeChange,
  onEntityIdChange,
  running,
  onRun,
}: {
  agent: AgentMeta;
  entityOptions: EntityOption[];
  entityType: string;
  entityId: string;
  onEntityTypeChange: (type: string) => void;
  onEntityIdChange: (id: string) => void;
  running: boolean;
  onRun: () => void;
}) {
  const selectClass =
    'h-[36px] w-full px-sm rounded-sm bg-light-surface text-light-on-surface border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary transition-colors duration-state-change';
  const options = entityOptions.filter((option) => option.type === entityType);

  return (
    <article className="bg-light-surface border border-light-outline rounded p-md flex flex-col gap-sm">
      <div className="flex items-start justify-between gap-sm">
        <h2 className="font-headline text-headline-md text-light-on-surface">{agent.title}</h2>
        <Icon
          name="support_agent"
          className="w-[20px] h-[20px] text-light-on-surface-variant shrink-0"
        />
      </div>
      <p className="font-body text-body-sm text-light-on-surface-variant flex-1">
        {agent.description}
      </p>
      {agent.requiresEntity && (
        <div className="flex flex-col sm:flex-row gap-sm">
          <label className="flex flex-col gap-xs sm:w-[140px]">
            <span className="font-label text-label-md text-light-on-surface">Entity type</span>
            <select
              value={entityType}
              onChange={(event) => {
                onEntityTypeChange(event.target.value);
                onEntityIdChange('');
              }}
              className={selectClass}
            >
              <option value="lead">Lead</option>
              <option value="company">Company</option>
              <option value="contact">Contact</option>
              <option value="deal">Deal</option>
            </select>
          </label>
          <label className="flex flex-col gap-xs flex-1 min-w-0">
            <span className="font-label text-label-md text-light-on-surface">Record</span>
            <select
              value={entityId}
              onChange={(event) => onEntityIdChange(event.target.value)}
              className={selectClass}
            >
              <option value="">Choose a record…</option>
              {options.map((option) => (
                <option key={option.id} value={option.id}>
                  {option.label}
                </option>
              ))}
            </select>
          </label>
        </div>
      )}
      <button
        type="button"
        onClick={onRun}
        disabled={running || (agent.requiresEntity && !entityId)}
        className={primaryButtonClass}
        aria-label={`Run ${agent.title}`}
      >
        <Icon
          name="progress_activity"
          className={`w-[16px] h-[16px] ${running ? 'animate-spin' : ''}`}
        />
        {running ? 'Running…' : 'Run agent'}
      </button>
    </article>
  );
}

/**
 * Full agents surface: registry cards, the suggestion feed (latest outputs),
 * and the persisted run log. The entity picker lazy-loads the records it can
 * target — one page of each collection, capped, so the panel stays light.
 */
export function AgentsPanel() {
  const [runs, setRuns] = useState<AgentRun[]>([]);
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [runningAgent, setRunningAgent] = useState<AgentName | null>(null);
  const [error, setError] = useState('');
  const [entityOptions, setEntityOptions] = useState<EntityOption[]>([]);
  const [entityType, setEntityType] = useState('lead');
  const [entityId, setEntityId] = useState('');
  const [selectedRunId, setSelectedRunId] = useState<string | null>(null);
  const [agentFilter, setAgentFilter] = useState<'all' | AgentName>('all');
  const [query, setQuery] = useState('');
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [refreshFailed, setRefreshFailed] = useState(false);
  const [lastRefreshedAt, setLastRefreshedAt] = useState<Date | null>(null);
  const refreshingRef = useRef(false);

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      const [companies, contacts, deals, leadsEnvelope, runsEnvelope] = await Promise.all([
        listCompanies(),
        listContacts({ pageSize: 100 }),
        listDeals({ pageSize: 100 }),
        fetchLeads(1, 100),
        fetchAgentRuns(),
      ]);
      const options: EntityOption[] = [
        ...companies.data.map((row) => ({ type: 'company' as const, label: row.name, id: row.id })),
        ...contacts.data.map((row) => ({ type: 'contact' as const, label: row.name, id: row.id })),
        ...deals.data.map((row) => ({ type: 'deal' as const, label: row.name, id: row.id })),
        ...leadsEnvelope.data.map((row) => ({
          type: 'lead' as const,
          label: row.name,
          id: row.id,
        })),
      ];
      setEntityOptions(options);
      setRuns(runsEnvelope.data);
      setLastRefreshedAt(new Date());
      setStatus('ready');
    } catch {
      setStatus('error');
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  /**
   * Background refresh (issue #63): re-fetches only the run log, never the
   * entity options, and never flips the panel back to its loading skeleton.
   * A failed poll keeps the last loaded runs and raises the quiet notice.
   */
  const refreshRuns = useCallback(async () => {
    if (refreshingRef.current) {
      return;
    }
    refreshingRef.current = true;
    setRefreshing(true);
    try {
      const runsEnvelope = await fetchAgentRuns();
      setRuns(runsEnvelope.data);
      setLastRefreshedAt(new Date());
      setRefreshFailed(false);
    } catch {
      setRefreshFailed(true);
    } finally {
      refreshingRef.current = false;
      setRefreshing(false);
    }
  }, []);

  // Auto-refresh polls every 30s while the tab is visible; hidden tabs skip
  // the tick and catch up the moment they become visible again.
  useEffect(() => {
    if (!autoRefresh) {
      return;
    }

    const tick = () => {
      if (typeof document !== 'undefined' && document.visibilityState !== 'visible') {
        return;
      }
      void refreshRuns();
    };
    const onVisibilityChange = () => {
      if (typeof document !== 'undefined' && document.visibilityState === 'visible') {
        void refreshRuns();
      }
    };

    const intervalId = window.setInterval(tick, AUTO_REFRESH_MS);
    document.addEventListener('visibilitychange', onVisibilityChange);

    return () => {
      window.clearInterval(intervalId);
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, [autoRefresh, refreshRuns]);

  const trigger = async (agent: AgentMeta) => {
    setRunningAgent(agent.name);
    setError('');
    try {
      const run = agent.requiresEntity
        ? await runAgent(agent.name, entityType, entityId)
        : await runAgent(agent.name);
      setRuns((prev) => [run, ...prev]);
      setSelectedRunId(run.id);
    } catch (err) {
      setError(
        err instanceof Error && (err.message === 'entity_required' || err.message === 'not_found')
          ? 'Pick a valid record for this agent first.'
          : 'The agent run failed — please retry.',
      );
    } finally {
      setRunningAgent(null);
    }
  };

  const latestPerAgent = useMemo(() => {
    const seen = new Set<string>();
    const latest: AgentRun[] = [];
    for (const run of runs) {
      if (!seen.has(run.agent)) {
        seen.add(run.agent);
        latest.push(run);
      }
    }

    return latest;
  }, [runs]);

  const filteredRuns = useMemo(() => {
    const needle = query.trim().toLowerCase();

    return runs.filter((run) => {
      if (agentFilter !== 'all' && run.agent !== agentFilter) {
        return false;
      }
      if (!needle) {
        return true;
      }
      const title = AGENTS.find((agent) => agent.name === run.agent)?.title ?? run.agent;

      return (
        run.input_summary.toLowerCase().includes(needle) || title.toLowerCase().includes(needle)
      );
    });
  }, [runs, agentFilter, query]);

  const timelineGroups = useMemo(() => {
    const groups: Array<{ key: string; label: string; runs: AgentRun[] }> = [];

    for (const run of filteredRuns) {
      const key = dayKey(run.created_at);
      const last = groups[groups.length - 1];

      if (last && last.key === key) {
        last.runs.push(run);
      } else {
        groups.push({ key, label: dayLabel(run.created_at), runs: [run] });
      }
    }

    return groups;
  }, [filteredRuns]);

  const filtersActive = agentFilter !== 'all' || query.trim() !== '';

  const clearFilters = () => {
    setAgentFilter('all');
    setQuery('');
  };

  const selectedRun = runs.find((run) => run.id === selectedRunId) ?? null;

  if (status === 'loading') {
    return (
      <div className="flex flex-col gap-md" role="status" aria-live="polite">
        <span className="sr-only">Loading agents</span>
        <div
          className="h-24 w-full bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
        <div
          className="h-24 w-2/3 bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
      </div>
    );
  }
  if (status === 'error') {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-error" />
        <p className="font-body text-body-md text-light-on-surface">
          Something went wrong loading the agents. Please retry.
        </p>
        <button type="button" onClick={() => void load()} className={primaryButtonClass}>
          <Icon name="refresh" className="w-[18px] h-[18px]" />
          Retry
        </button>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-lg min-w-0">
      {error && (
        <p role="alert" className="font-body text-body-sm text-error">
          {error}
        </p>
      )}

      <section aria-label="Agent registry" className="grid grid-cols-1 md:grid-cols-2 gap-md">
        {AGENTS.map((agent) => (
          <AgentCard
            key={agent.name}
            agent={agent}
            entityOptions={entityOptions}
            entityType={entityType}
            entityId={entityId}
            onEntityTypeChange={setEntityType}
            onEntityIdChange={setEntityId}
            running={runningAgent === agent.name}
            onRun={() => void trigger(agent)}
          />
        ))}
      </section>

      <section aria-label="Suggestion feed" className="flex flex-col gap-md">
        <h2 className="font-headline text-headline-md text-light-on-surface">Suggestion feed</h2>
        {latestPerAgent.length === 0 ? (
          <p className="font-body text-body-md text-light-on-surface-variant">
            No agent runs yet — trigger an agent above and its suggestions land here.
          </p>
        ) : (
          <div className="grid grid-cols-1 lg:grid-cols-2 gap-md">
            {latestPerAgent.map((run) => (
              <article
                key={run.id}
                className="bg-light-surface border border-light-outline rounded p-md flex flex-col gap-sm"
              >
                <header className="flex items-center justify-between gap-sm">
                  <h3 className="font-label text-label-lg text-light-on-surface">
                    {AGENTS.find((agent) => agent.name === run.agent)?.title ?? run.agent}
                  </h3>
                  <span className="font-label text-label-md text-light-on-surface-variant shrink-0">
                    confidence {formatConfidence(run.confidence)}
                  </span>
                </header>
                <RunOutput run={run} />
              </article>
            ))}
          </div>
        )}
      </section>

      <section aria-label="Run log" className="flex flex-col gap-md min-w-0">
        <div className="flex items-center justify-between gap-sm flex-wrap">
          <h2 className="font-headline text-headline-md text-light-on-surface">Run log</h2>
          <div className="flex items-center gap-sm">
            <span
              aria-live="polite"
              className="font-body text-body-sm text-light-on-surface-variant"
            >
              {refreshing
                ? 'Refreshing…'
                : lastRefreshedAt
                  ? `Last refreshed ${refreshedFormat.format(lastRefreshedAt)}`
                  : ''}
            </span>
            <button
              type="button"
              onClick={() => setAutoRefresh((value) => !value)}
              aria-pressed={autoRefresh}
              aria-label={autoRefresh ? 'Pause auto-refresh' : 'Resume auto-refresh'}
              className={secondaryButtonClass}
            >
              <Icon
                name="refresh"
                className={`w-[16px] h-[16px] ${refreshing ? 'animate-spin' : ''}`}
              />
              Auto-refresh
            </button>
          </div>
        </div>
        {runs.length === 0 ? (
          <p className="font-body text-body-md text-light-on-surface-variant">
            No runs yet — trigger an agent above and every run lands here with its agent, input, and
            confidence.
          </p>
        ) : (
          <>
            {refreshFailed && (
              <p role="status" className="font-body text-body-sm text-light-on-surface-variant">
                Background refresh failed — showing the last loaded runs.
              </p>
            )}
            <div className="flex flex-col sm:flex-row gap-sm sm:items-end">
              <label className="flex flex-col gap-xs sm:w-[200px]">
                <span className="font-label text-label-md text-light-on-surface">
                  Filter by agent
                </span>
                <select
                  value={agentFilter}
                  onChange={(event) => setAgentFilter(event.target.value as 'all' | AgentName)}
                  className={filterControlClass}
                >
                  {AGENT_FILTER_OPTIONS.map((option) => (
                    <option key={option.value} value={option.value}>
                      {option.label}
                    </option>
                  ))}
                </select>
              </label>
              <label className="flex flex-col gap-xs flex-1 min-w-0">
                <span className="font-label text-label-md text-light-on-surface">
                  Search run summaries
                </span>
                <input
                  type="search"
                  value={query}
                  onChange={(event) => setQuery(event.target.value)}
                  placeholder="e.g. scored, Deal Risk"
                  className={filterControlClass}
                />
              </label>
            </div>
            {filtersActive && (
              <p className="font-body text-body-sm text-light-on-surface-variant">
                Showing {filteredRuns.length} of {runs.length} runs
              </p>
            )}
            {filteredRuns.length === 0 ? (
              <div className="bg-light-surface border border-light-outline rounded p-md flex flex-col items-start gap-sm">
                <p className="font-body text-body-md text-light-on-surface-variant">
                  No runs match the current filters.
                </p>
                <button type="button" onClick={clearFilters} className={secondaryButtonClass}>
                  Clear filters
                </button>
              </div>
            ) : (
              <div className="w-full bg-light-surface border border-light-outline rounded overflow-hidden">
                <ol className="flex flex-col divide-y divide-light-outline">
                  {timelineGroups.map((group) => (
                    <li key={group.key} className="px-md py-sm">
                      <h3 className="font-label text-label-md text-light-on-surface-variant">
                        {group.label}
                      </h3>
                      <ul className="mt-xs flex flex-col">
                        {group.runs.map((run) => {
                          const selected = run.id === selectedRunId;

                          return (
                            <li key={run.id} className="relative pl-lg py-xs">
                              <span
                                aria-hidden
                                className={`absolute left-0 top-1/2 -translate-y-1/2 w-[10px] h-[10px] rounded-full transition-colors duration-state-change ${
                                  selected ? 'bg-light-primary' : 'bg-light-outline'
                                }`}
                              />
                              <button
                                type="button"
                                onClick={() => setSelectedRunId(run.id)}
                                aria-pressed={selected}
                                className={`w-full text-left py-xs pr-sm rounded-sm transition-colors duration-state-change ${
                                  selected
                                    ? 'bg-light-surface-container'
                                    : 'hover:bg-light-surface-container'
                                }`}
                              >
                                <span className="flex items-center justify-between gap-sm">
                                  <span className="font-label text-label-lg text-light-on-surface">
                                    {AGENTS.find((agent) => agent.name === run.agent)?.title ??
                                      run.agent}
                                  </span>
                                  <span className="flex items-center gap-xs shrink-0">
                                    <span className="font-body text-body-sm text-light-on-surface-variant tabular-nums">
                                      {formatWhen(run.created_at)}
                                    </span>
                                    <span
                                      aria-hidden
                                      className="font-body text-body-sm text-light-on-surface-variant"
                                    >
                                      ·
                                    </span>
                                    <span className="font-body text-body-sm text-light-on-surface tabular-nums">
                                      {formatConfidence(run.confidence)}
                                    </span>
                                  </span>
                                </span>
                                <span className="block font-body text-body-sm text-light-on-surface-variant break-words min-w-0">
                                  {run.input_summary}
                                </span>
                              </button>
                            </li>
                          );
                        })}
                      </ul>
                    </li>
                  ))}
                </ol>
              </div>
            )}
          </>
        )}
        {selectedRun && (
          <article className="bg-light-surface border border-light-outline rounded p-md flex flex-col gap-sm">
            <header className="flex items-center justify-between gap-sm flex-wrap">
              <h3 className="font-label text-label-lg text-light-on-surface">
                {AGENTS.find((agent) => agent.name === selectedRun.agent)?.title ??
                  selectedRun.agent}{' '}
                · {formatWhen(selectedRun.created_at)}
              </h3>
              <span className="font-body text-body-sm text-light-on-surface-variant">
                input: {selectedRun.input_summary}
              </span>
            </header>
            <RunOutput run={selectedRun} />
          </article>
        )}
      </section>
    </div>
  );
}
