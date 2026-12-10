'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState } from 'react';

import { Icon } from '@/components/icons';
import {
  dismissSuggestion,
  fetchLead,
  fetchSuggestions,
  mergeSuggestion,
  type LeadRecord,
  type Suggestion,
} from '@/lib/resolve';

// min-w-0: these articles are grid children of the split-view tracks, so
// without it min-width: auto floors every track at the longest unbreakable
// token (an email address) and the page scrolls sideways (measured 152px at
// 360px, 266px at 1024px). break-words on the text blocks lets long tokens
// wrap once the track shrinks.
const cardClasses =
  'h-full min-w-0 bg-light-surface border border-light-outline rounded p-lg shadow-[0_1px_2px_rgba(0,0,0,0.04)] flex flex-col gap-md';

const primaryButton =
  'inline-flex items-center justify-center w-full h-[40px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-lg hover:opacity-90 disabled:opacity-60 transition-opacity duration-state-change';

const tertiaryButton =
  'inline-flex items-center justify-center w-full h-[40px] px-md rounded-sm bg-transparent text-light-on-surface-variant font-label text-label-lg hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change';

type Phase = 'loading' | 'ready' | 'empty' | 'error';

interface LeadPair {
  original: LeadRecord;
  suggested: LeadRecord;
}

/**
 * The duplicate-resolution review view (issue #42) per the
 * `entityflow_duplicate_resolution` Stitch design, closing the #39 UI gap:
 * pending suggestions from the #41 API are reviewed one at a time — original
 * record vs AI-suggested match, confidence badge, Merge Records (marks the
 * suggestion merged; the first record becomes canonical) and Ignore
 * (dismisses) — with the conflicting fields laid out read-only underneath:
 * the #41 API takes no field selection, so the view must not promise one.
 */
export function ResolutionView() {
  const [phase, setPhase] = useState<Phase>('loading');
  const [queue, setQueue] = useState<Suggestion[]>([]);
  const [reviewed, setReviewed] = useState(0);
  const [total, setTotal] = useState(0);
  const [pair, setPair] = useState<LeadPair | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const loadQueue = useCallback(async () => {
    setPhase('loading');
    try {
      const pending = await fetchSuggestions();
      setQueue(pending);
      setTotal(pending.length);
      setReviewed(0);
      setPhase(pending.length === 0 ? 'empty' : 'ready');
    } catch {
      setError('Suggestions could not be loaded — please retry.');
      setPhase('error');
    }
  }, []);

  useEffect(() => {
    void loadQueue();
  }, [loadQueue]);

  // Enrich the head of the queue with the full lead records.
  useEffect(() => {
    if (phase !== 'ready' || queue.length === 0) {
      setPair(null);

      return;
    }
    const current = queue[0];
    let stale = false;
    const refs = current.leads;
    Promise.all(refs.map((ref) => fetchLead(ref.id).catch(() => emptyRecord(ref.id, ref.name))))
      .then((records) => {
        if (stale) {
          return;
        }
        const original = records[0] ?? emptyRecord(refs[0].id, refs[0].name);
        const suggested = records[1] ?? emptyRecord(refs[1]?.id ?? '', refs[1]?.name ?? '');
        setPair({ original, suggested });
      })
      .catch(() => {
        if (!stale) {
          setPair(null);
        }
      });

    return () => {
      stale = true;
    };
  }, [phase, queue]);

  const advance = (next: Suggestion[]) => {
    setQueue(next);
    setReviewed((count) => count + 1);
    if (next.length === 0) {
      setPhase('empty');
    }
  };

  const handleMerge = async () => {
    const current = queue[0];
    if (!current) {
      return;
    }
    setBusy(true);
    setError('');
    try {
      await mergeSuggestion(current.id);
      advance(queue.slice(1));
    } catch {
      setError('The merge could not be applied — please retry.');
    } finally {
      setBusy(false);
    }
  };

  const handleDismiss = async () => {
    const current = queue[0];
    if (!current) {
      return;
    }
    setBusy(true);
    setError('');
    try {
      await dismissSuggestion(current.id);
      advance(queue.slice(1));
    } catch {
      setError('The suggestion could not be dismissed — please retry.');
    } finally {
      setBusy(false);
    }
  };

  if (phase === 'loading') {
    return (
      <div className="flex flex-col gap-md" role="status" aria-live="polite">
        <span className="sr-only">Loading suggestions</span>
        <span className="font-body text-body-sm text-light-on-surface-variant">
          Loading suggestions…
        </span>
        <div
          className="h-6 w-1/3 bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
        <div
          className="h-6 w-2/3 bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
      </div>
    );
  }

  if (phase === 'error') {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-error" />
        <p className="font-body text-body-md text-light-on-surface">{error}</p>
        <button type="button" onClick={() => void loadQueue()} className={tertiaryButton}>
          Retry
        </button>
      </div>
    );
  }

  if (phase === 'empty') {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="check_circle" className="w-[32px] h-[32px] text-success" />
        <p className="font-body text-body-md text-light-on-surface">
          No pending duplicates. Run Resolve again from the Leads table to check for new clusters.
        </p>
        <Link href="/leads" className={tertiaryButton}>
          Back to leads
        </Link>
      </div>
    );
  }

  const current = queue[0];
  const position = Math.min(reviewed + 1, total);

  return (
    <div className="flex flex-col gap-xl">
      <div className="flex items-center justify-end">
        <span
          className="font-label text-label-md text-light-on-surface-variant tabular-nums"
          role="status"
        >
          {position} of {total} pending
        </span>
      </div>
      <section
        aria-label="Record comparison"
        className="grid grid-cols-1 lg:grid-cols-[1fr_200px_1fr] items-stretch gap-lg"
      >
        <article className={cardClasses}>
          <header className="flex items-center justify-between pb-sm border-b border-light-outline">
            <span className="font-label text-label-md text-light-on-surface-variant uppercase">
              Original Record
            </span>
            <span className="font-label text-label-md text-light-on-surface-variant tabular-nums">
              {pair?.original.id ?? current.leads[0].id}
            </span>
          </header>
          <div className="flex flex-col gap-sm break-words">
            <h2 className="font-headline text-headline-md text-light-on-surface">
              {pair?.original.name || current.leads[0].name}
            </h2>
            <p className="font-body text-body-md text-light-on-surface">
              {pair?.original.company || '—'}
            </p>
            <p className="font-body text-body-md text-light-on-surface-variant">
              {pair?.original.email || '—'}
            </p>
          </div>
          <div className="mt-auto pt-md border-t border-light-outline text-light-on-surface-variant">
            <span className="font-body text-body-sm">Source: CRM record</span>
          </div>
        </article>

        <div className="flex flex-col items-center justify-center gap-md py-md">
          <span
            role="status"
            className={`inline-flex items-center px-md py-xs rounded-full font-label text-label-md tabular-nums ${
              current.confidence >= 0.8
                ? 'bg-success text-on-success'
                : 'bg-warning text-on-warning'
            }`}
          >
            {Math.round(current.confidence * 100)}% Match
          </span>

          <div className="w-full flex flex-col gap-sm">
            <button
              type="button"
              onClick={() => void handleMerge()}
              disabled={busy}
              className={primaryButton}
            >
              Merge Records
            </button>
            <button
              type="button"
              onClick={() => void handleDismiss()}
              disabled={busy}
              className={tertiaryButton}
            >
              Ignore
            </button>
          </div>
          {error && (
            <p role="alert" className="font-body text-body-sm text-error text-center">
              {error}
            </p>
          )}
        </div>

        <article className={cardClasses}>
          <header className="flex items-center justify-between pb-sm border-b border-light-outline">
            <span className="font-label text-label-md text-light-on-surface-variant uppercase">
              AI Suggested Match
            </span>
            <span className="font-label text-label-md text-light-on-surface-variant tabular-nums">
              {pair?.suggested.id ?? current.leads[1]?.id ?? ''}
            </span>
          </header>
          <div className="flex flex-col gap-sm break-words">
            <h2 className="font-headline text-headline-md text-light-on-surface">
              {pair?.suggested.name || current.leads[1]?.name || ''}
            </h2>
            <p className="font-body text-body-md text-light-on-surface">
              {pair?.suggested.company || '—'}
            </p>
            <p className="font-body text-body-md text-light-on-surface-variant">
              {pair?.suggested.email || '—'}
            </p>
          </div>
          <div className="mt-auto pt-md border-t border-light-outline text-light-on-surface-variant">
            <span className="font-body text-body-sm">Source: AI resolution</span>
          </div>
        </article>
      </section>

      <ConflictingFields original={pair?.original} suggested={pair?.suggested} />
    </div>
  );
}

function emptyRecord(id: string, name: string): LeadRecord {
  return { id, name, company: '', email: '' };
}

const CONFLICT_FIELDS: Array<{ key: 'name' | 'company' | 'email'; label: string }> = [
  { key: 'name', label: 'Full Name' },
  { key: 'company', label: 'Company Name' },
  { key: 'email', label: 'Email' },
];

/**
 * The design's "Conflicting Fields" table: one row per field whose canonical
 * value is contested between the two records; identical fields are skipped.
 * Read-only by design: the #41 API takes no field selection on merge (the
 * first record becomes canonical), so selectable radios would promise a
 * choice the API cannot honor.
 */
function ConflictingFields({
  original,
  suggested,
}: {
  original?: LeadRecord;
  suggested?: LeadRecord;
}) {
  if (!original || !suggested) {
    return null;
  }

  const conflicts = CONFLICT_FIELDS.filter(({ key }) => original[key] !== suggested[key]);
  if (conflicts.length === 0) {
    return null;
  }

  // Row captions stay visible on narrow viewports where the three-column
  // grid stacks; on desktop they are sr-only (the hint above and the split
  // view's Original/AI Suggested headers carry the orientation).
  const columnLabel =
    'font-label text-label-sm text-light-on-surface-variant uppercase tracking-wide md:sr-only';

  return (
    <section
      aria-label="Conflicting fields"
      className="bg-light-surface border border-light-outline rounded overflow-hidden"
    >
      <header className="px-lg py-md border-b border-light-outline bg-light-background flex items-center justify-between gap-sm">
        <h2 className="font-title text-title-md text-light-on-surface">Conflicting Fields</h2>
        <span className="font-body text-body-sm text-light-on-surface-variant text-right">
          Read-only — the first record becomes canonical on merge
        </span>
      </header>

      <div className="divide-y divide-light-outline">
        {conflicts.map(({ key, label }) => (
          <div
            key={key}
            className="grid grid-cols-1 md:grid-cols-[200px_1fr_1fr] items-start gap-md px-lg py-md"
          >
            <div className="flex min-w-0 flex-col gap-xs break-words">
              <span className={`${columnLabel}`}>Field</span>
              <span className="font-label text-label-lg text-light-on-surface">{label}</span>
            </div>
            <div className="flex min-w-0 flex-col gap-xs break-words">
              <span className={columnLabel}>First record — canonical on merge</span>
              <span className="font-body text-body-md text-light-on-surface">{original[key]}</span>
            </div>
            <div className="flex min-w-0 flex-col gap-xs break-words">
              <span className={columnLabel}>Suggested match</span>
              <span className="font-body text-body-md text-light-on-surface">{suggested[key]}</span>
            </div>
          </div>
        ))}
      </div>
    </section>
  );
}
