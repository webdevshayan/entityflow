'use client';

import { useCallback, useEffect, useState } from 'react';

import {
  AGENT_KINDS,
  fetchAgentRuns,
  parseRunOutput,
  runAgent,
  type AgentKind,
  type AgentResults,
  type AgentRun,
  type CreatedTask,
  type DealRiskItem,
  type LeadScore,
  type Suggestion,
} from '@/lib/agents';

import { CrmError, CrmLoading } from '@/components/crm/states';
import { Icon } from '@/components/icons';

const kindLabel: Record<AgentKind, string> = {
  lead_scoring: 'Lead scoring',
  next_best_action: 'Next best action',
  deal_risk: 'Deal risk',
  auto_task: 'Auto tasks',
  automation_rules: 'Automation rules',
};

const kindHint: Record<AgentKind, string> = {
  lead_scoring: 'Scores leads 0-100 from recency and engagement rules.',
  next_best_action: 'Suggests the single next step per deal and lead.',
  deal_risk: 'Flags deals stalled in their stage past the threshold.',
  auto_task: 'Creates deduped follow-up tasks for at-risk deals.',
  automation_rules: 'Stalled deal (N days) -> follow-up task, idempotent.',
};

type Status = 'loading' | 'ready' | 'error';

/**
 * Agents panel: trigger each deterministic agent, read the latest results,
 * and audit the run log. Every run is logged server-side (agent, input
 * summary, output, confidence); the panel renders that log as-is.
 */
export function AgentsPanel() {
  const [status, setStatus] = useState<Status>('loading');
  const [runs, setRuns] = useState<AgentRun[]>([]);
  const [running, setRunning] = useState<AgentKind | ''>('');
  const [lastResults, setLastResults] = useState<{ kind: AgentKind; results: AgentResults } | null>(
    null,
  );
  const [runError, setRunError] = useState('');
  const [page, setPage] = useState(1);
  const [totalPages, setTotalPages] = useState(1);

  const load = useCallback(async (target: number) => {
    setStatus('loading');
    try {
      const envelope = await fetchAgentRuns(target);
      setPage(target);
      setTotalPages(envelope.totalPages);
      setRuns(envelope.data);
      setStatus('ready');
    } catch {
      setStatus('error');
    }
  }, []);

  useEffect(() => {
    void load(1);
  }, [load]);

  const dispatch = async (kind: AgentKind) => {
    setRunning(kind);
    setRunError('');
    try {
      const { results } = await runAgent(kind);
      setLastResults({ kind, results });
      await load(1);
    } catch {
      setRunError(`${kindLabel[kind]} could not run — check your connection, then retry.`);
    } finally {
      setRunning('');
    }
  };

  const latest = runs[0] ?? null;

  return (
    <div className="flex flex-col gap-lg">
      <section
        aria-label="Trigger agents"
        className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-md"
      >
        {AGENT_KINDS.map((kind) => (
          <button
            key={kind}
            type="button"
            onClick={() => void dispatch(kind)}
            disabled={running !== ''}
            className="text-left bg-light-surface border border-light-outline rounded p-md flex flex-col gap-xs hover:bg-light-surface-container disabled:opacity-60 transition-colors duration-state-change"
          >
            <span className="flex items-center gap-sm font-label text-label-lg text-light-on-surface">
              {running === kind ? (
                <Icon name="progress_activity" className="w-[16px] h-[16px] animate-spin" />
              ) : (
                <Icon name="group" className="w-[16px] h-[16px] text-light-primary" />
              )}
              {kindLabel[kind]}
            </span>
            <span className="font-body text-body-sm text-light-on-surface-variant">
              {kindHint[kind]}
            </span>
          </button>
        ))}
      </section>

      {runError && (
        <p role="alert" className="font-body text-body-sm text-error">
          {runError}
        </p>
      )}

      {lastResults && <ResultsBlock kind={lastResults.kind} results={lastResults.results} />}
      {!lastResults && latest && (
        <section
          aria-label="Latest run output"
          className="bg-light-surface border border-light-outline rounded p-md"
        >
          <h2 className="font-label text-label-lg text-light-on-surface mb-sm">
            Latest run — {kindLabel[latest.agent as AgentKind] ?? latest.agent}
          </h2>
          <p className="font-label text-label-md text-light-on-surface-variant mb-md">
            {latest.input_summary} · confidence {latest.confidence.toFixed(2)}
          </p>
          <ResultsBlock
            kind={(latest.agent as AgentKind) ?? 'deal_risk'}
            results={parseRunOutput<AgentResults>(latest) ?? {}}
          />
        </section>
      )}

      <section
        aria-label="Run log"
        className="w-full bg-light-surface border border-light-outline rounded overflow-hidden"
      >
        <header className="px-md py-sm border-b border-light-outline bg-light-background">
          <h2 className="font-label text-label-lg text-light-on-surface">Run log</h2>
        </header>
        {status === 'loading' && <CrmLoading label="the run log" />}
        {status === 'error' && (
          <CrmError
            message="The run log could not load — check your connection, then retry."
            onRetry={() => void load(page)}
          />
        )}
        {status === 'ready' && runs.length === 0 && (
          <p className="px-md py-md font-body text-body-md text-light-on-surface-variant">
            No runs yet — trigger an agent above.
          </p>
        )}
        {status === 'ready' && runs.length > 0 && (
          <ol className="divide-y divide-light-outline">
            {runs.map((run) => (
              <li key={run.id} className="px-md py-md flex flex-col gap-xs">
                <div className="flex flex-wrap items-center justify-between gap-sm">
                  <span className="font-label text-label-md text-light-on-surface">
                    {kindLabel[run.agent as AgentKind] ?? run.agent}
                  </span>
                  <span className="font-label text-label-md text-light-on-surface-variant tabular-nums">
                    {formatWhen(run.created_at)}
                  </span>
                </div>
                <span className="font-body text-body-sm text-light-on-surface-variant">
                  {run.input_summary} · confidence {run.confidence.toFixed(2)}
                </span>
              </li>
            ))}
          </ol>
        )}
        {status === 'ready' && runs.length > 0 && totalPages > 1 && (
          <div className="flex items-center justify-between px-md py-sm border-t border-light-outline bg-light-background">
            <span className="font-label text-label-md text-light-on-surface-variant tabular-nums">
              Page {page} / {totalPages}
            </span>
            <div className="flex items-center gap-xs">
              <button
                type="button"
                aria-label="Previous page"
                disabled={page <= 1}
                onClick={() => void load(page - 1)}
                className="p-sm rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container disabled:opacity-40 transition-colors duration-state-change"
              >
                <Icon name="arrow_back" className="w-[16px] h-[16px]" />
              </button>
              <button
                type="button"
                aria-label="Next page"
                disabled={page >= totalPages}
                onClick={() => void load(page + 1)}
                className="p-sm rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container disabled:opacity-40 transition-colors duration-state-change"
              >
                <Icon name="expand_more" className="w-[16px] h-[16px] -rotate-90" />
              </button>
            </div>
          </div>
        )}
      </section>
    </div>
  );
}

/** ResultsBlock renders whichever result family the dispatched agent returns. */
function ResultsBlock({ kind, results }: { kind: AgentKind; results: AgentResults }) {
  if (kind === 'lead_scoring') {
    const scores = (results.lead_scoring ?? []) as LeadScore[];
    if (scores.length === 0) {
      return <EmptyResults kind={kind} />;
    }

    return (
      <ol className="w-full bg-light-surface border border-light-outline rounded divide-y divide-light-outline overflow-hidden">
        {scores.map((score) => (
          <li key={score.lead_id} className="px-md py-md flex items-center justify-between gap-md">
            <div className="min-w-0">
              <p className="font-label text-label-md text-light-on-surface">
                {score.name || score.lead_id.slice(0, 8)}
              </p>
              <p className="font-body text-body-sm text-light-on-surface-variant truncate">
                {score.reasons.join('; ')}
              </p>
            </div>
            <span className="font-label text-label-lg text-light-on-surface tabular-nums shrink-0">
              {score.score}
            </span>
          </li>
        ))}
      </ol>
    );
  }

  if (kind === 'deal_risk') {
    const risky = (results.deal_risk ?? []) as DealRiskItem[];
    if (risky.length === 0) {
      return <EmptyResults kind={kind} />;
    }

    return (
      <ol className="w-full bg-light-surface border border-light-outline rounded divide-y divide-light-outline overflow-hidden">
        {risky.map((item) => (
          <li key={item.deal_id} className="px-md py-md flex items-center justify-between gap-md">
            <div className="min-w-0">
              <p className="font-label text-label-md text-light-on-surface">{item.title}</p>
              <p className="font-body text-body-sm text-light-on-surface-variant truncate">
                {item.reasons.join('; ')}
              </p>
            </div>
            <span
              className={`shrink-0 inline-flex items-center px-sm py-xs rounded-full font-label text-label-md ${
                item.risk === 'high'
                  ? 'bg-error-container text-on-error-container'
                  : item.risk === 'medium'
                    ? 'bg-warning-container text-on-warning-container'
                    : 'bg-light-surface-container text-light-on-surface'
              }`}
            >
              {item.risk} · {item.days_in_stage}d
            </span>
          </li>
        ))}
      </ol>
    );
  }

  if (kind === 'next_best_action') {
    const suggestions = (results.next_best_action ?? []) as Suggestion[];
    if (suggestions.length === 0) {
      return <EmptyResults kind={kind} />;
    }

    return (
      <ol className="w-full bg-light-surface border border-light-outline rounded divide-y divide-light-outline overflow-hidden">
        {suggestions.map((suggestion) => (
          <li key={`${suggestion.entity_type}-${suggestion.entity_id}`} className="px-md py-md">
            <p className="font-label text-label-md text-light-on-surface">
              {suggestion.entity_type}:{' '}
              {suggestion.entity_title || suggestion.entity_id.slice(0, 8)}
            </p>
            <p className="font-body text-body-md text-light-on-surface mt-xs">
              {suggestion.action}
            </p>
          </li>
        ))}
      </ol>
    );
  }

  const created = ((results.auto_task ?? []) as CreatedTask[]).concat(
    (results.automation_rules ?? []) as CreatedTask[],
  );
  if (created.length === 0) {
    return <EmptyResults kind={kind} />;
  }

  return (
    <ol className="w-full bg-light-surface border border-light-outline rounded divide-y divide-light-outline overflow-hidden">
      {created.map((task) => (
        <li key={task.id} className="px-md py-md font-body text-body-md text-light-on-surface">
          {task.title} <span className="text-light-on-surface-variant">(open follow-up)</span>
        </li>
      ))}
    </ol>
  );
}

function EmptyResults({ kind }: { kind: AgentKind }) {
  return (
    <div className="w-full bg-light-surface border border-light-outline rounded p-md">
      <p className="font-body text-body-md text-light-on-surface-variant">
        {kindLabel[kind]} found nothing to act on right now.
      </p>
    </div>
  );
}

/** formatWhen renders the run timestamp as a short local string. */
function formatWhen(iso: string): string {
  const when = new Date(iso);
  if (Number.isNaN(when.getTime())) {
    return '';
  }

  return when.toLocaleString('en-US', {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  });
}
