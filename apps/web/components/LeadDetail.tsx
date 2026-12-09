'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState } from 'react';

import { fetchLead, type Lead } from '@/lib/leads';

import { ActivityFeed } from '@/components/ActivityFeed';
import { primaryButtonClass } from '@/components/Modal';
import { Icon } from '@/components/icons';

/**
 * Lead detail (GET /api/leads/{id}): the original lead row with its notes
 * and the per-entity activity feed. Search hits link here, and agents file
 * suggestions against it via the same entity_type/entity_id wiring.
 */
export function LeadDetail({ id }: { id: string }) {
  const [lead, setLead] = useState<Lead | null>(null);
  const [status, setStatus] = useState<'loading' | 'ready' | 'not-found' | 'error'>('loading');

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      setLead(await fetchLead(id));
      setStatus('ready');
    } catch (err) {
      setStatus(err instanceof Error && err.message.includes('404') ? 'not-found' : 'error');
    }
  }, [id]);

  useEffect(() => {
    void load();
  }, [load]);

  if (status === 'loading') {
    return (
      <div className="flex flex-col gap-md" role="status" aria-live="polite">
        <span className="sr-only">Loading lead</span>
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
  if (status === 'not-found') {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-light-on-surface-variant" />
        <p className="font-body text-body-md text-light-on-surface">
          This lead does not exist or is not yours.
        </p>
        <Link href="/leads" className={primaryButtonClass}>
          Back to leads
        </Link>
      </div>
    );
  }
  if (status === 'error' || !lead) {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-error" />
        <p className="font-body text-body-md text-light-on-surface">
          Something went wrong loading this lead. Please retry.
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
      <section
        aria-label="Lead record"
        className="bg-light-surface border border-light-outline rounded p-md flex flex-col gap-md"
      >
        <div className="min-w-0">
          <h2 className="font-headline text-headline-md text-light-on-surface break-words">
            {lead.name}
          </h2>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            {lead.company || 'No company'}
          </p>
        </div>
        <dl className="grid grid-cols-1 sm:grid-cols-2 gap-md">
          <div className="flex flex-col gap-xs min-w-0">
            <dt className="font-label text-label-md text-light-on-surface-variant">Email</dt>
            <dd className="font-body text-body-md text-light-on-surface truncate">
              {lead.email || '—'}
            </dd>
          </div>
          <div className="flex flex-col gap-xs min-w-0">
            <dt className="font-label text-label-md text-light-on-surface-variant">Imported</dt>
            <dd className="font-body text-body-md text-light-on-surface">
              {lead.created_at?.slice(0, 10) ?? '—'}
            </dd>
          </div>
        </dl>
        {lead.notes && (
          <p className="font-body text-body-md text-light-on-surface whitespace-pre-line break-words">
            {lead.notes}
          </p>
        )}
      </section>

      <section aria-label="Lead activity" className="flex flex-col gap-md min-w-0">
        <h2 className="font-headline text-headline-md text-light-on-surface">Activity</h2>
        <ActivityFeed entityType="lead" entityId={id} />
      </section>
    </div>
  );
}
