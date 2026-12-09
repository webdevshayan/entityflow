'use client';

import { useRouter } from 'next/navigation';
import { useCallback, useEffect, useState } from 'react';

import { resolveLeads } from '@/lib/ai';
import { useIsMobile } from '@/components/crm/states';
import { fetchLeads, type LeadsEnvelope } from '@/lib/leads';
import { Icon } from '@/components/icons';

type DashboardStatus = 'loading' | 'ready' | 'empty' | 'error';

const statusPill: Record<string, string> = {
  resolved: 'bg-success-container text-on-success-container',
  duplicate: 'bg-error-container text-on-error-container',
  pending: 'bg-warning-container text-on-warning-container',
};

const rowCell = 'px-md py-md font-body text-body-md text-light-on-surface';
const rowCellMuted = 'px-md py-md font-body text-body-md text-light-on-surface-variant';
const checkboxClass =
  'w-4 h-4 rounded-sm border-light-outline text-light-primary focus:ring-light-primary';

/**
 * Main leads table view (issue #5), redesigned to the
 * `entityflow_leads_dashboard` Stitch surface (issue #42): a selectable table
 * with status pills, the design's "Showing X-Y of Z" pagination footer, a
 * client-side search filter fed from the top bar, and a Resolve duplicates
 * action that drives POST /api/resolve (issue #8) for the selected rows and
 * hands over to the resolution review (issue #39/#42).
 */
export function LeadsDashboard({ filter = '' }: { filter?: string }) {
  const router = useRouter();
  const mobile = useIsMobile();
  const [status, setStatus] = useState<DashboardStatus>('loading');
  const [envelope, setEnvelope] = useState<LeadsEnvelope | null>(null);
  const [page, setPage] = useState(1);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [resolving, setResolving] = useState(false);
  const [resolveError, setResolveError] = useState('');

  const load = useCallback(async (target: number) => {
    setStatus('loading');
    setSelected(new Set());
    try {
      const result = await fetchLeads(target);
      setPage(target);
      setEnvelope(result);
      setStatus(result.data.length === 0 ? 'empty' : 'ready');
    } catch {
      setStatus('error');
    }
  }, []);

  useEffect(() => {
    void load(1);
  }, [load]);

  // Selections must not outlive the rows they came from: after a filter
  // change the previously selected ids can be hidden, so "{n} selected"
  // would exceed the visible rows and Resolve would submit records the
  // user cannot see. Reset the selection whenever the filter changes.
  useEffect(() => {
    setSelected(new Set());
  }, [filter]);

  const rows = (envelope?.data ?? []).filter((lead) => matchesFilter(lead, filter));
  const allSelected = rows.length > 0 && rows.every((lead) => selected.has(lead.id));

  const toggleAll = () => {
    setSelected(allSelected ? new Set() : new Set(rows.map((lead) => lead.id)));
  };

  const toggleRow = (id: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }

      return next;
    });
  };

  const resolveSelected = async () => {
    setResolving(true);
    setResolveError('');
    try {
      await resolveLeads(Array.from(selected));
      router.push('/leads/resolve');
    } catch {
      setResolveError('Resolution could not start — check your connection and key, then retry.');
      setResolving(false);
    }
  };

  if (status === 'loading') {
    return <LoadingSkeleton />;
  }
  if (status === 'empty') {
    return <EmptyState onImport={() => router.push('/leads/upload')} />;
  }
  if (status === 'error') {
    return <ErrorState page={page} onRetry={() => void load(page)} />;
  }
  return (
    <div className="flex flex-col gap-md">
      {selected.size > 0 && (
        <div className="flex items-center justify-between bg-light-surface border border-light-outline rounded px-md py-sm">
          <span className="font-label text-label-md text-light-on-surface-variant tabular-nums">
            {selected.size} selected
          </span>
          <button
            type="button"
            onClick={() => void resolveSelected()}
            disabled={resolving}
            className="inline-flex items-center justify-center gap-sm h-[32px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-md hover:opacity-90 disabled:opacity-60 transition-opacity duration-state-change"
          >
            <Icon name="join_full" className="w-[16px] h-[16px]" />
            {resolving ? 'Resolving…' : 'Resolve duplicates'}
          </button>
        </div>
      )}
      {resolveError && (
        <p role="alert" className="font-body text-body-sm text-error">
          {resolveError}
        </p>
      )}

      <div className="w-full bg-light-surface border border-light-outline rounded overflow-hidden">
        {/*
         * The table/card switch is matchMedia-driven (useIsMobile), not CSS
         * display toggles: the DOM carries exactly one copy of the rows at
         * any width, so screen readers never walk a duplicate list and no
         * viewport ever lays out a hidden second table.
         */}
        {!mobile && (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left">
              <caption className="sr-only">Leads for your tenant</caption>
              <thead>
                <tr className="border-b border-light-outline bg-light-background">
                  <th scope="col" className="w-12 px-md py-sm">
                    <input
                      type="checkbox"
                      aria-label="Select all leads"
                      checked={allSelected}
                      onChange={toggleAll}
                      className={checkboxClass}
                    />
                  </th>
                  {['Name', 'Company', 'Email', 'Status'].map((header) => (
                    <th
                      key={header}
                      scope="col"
                      className="px-md py-sm font-label text-label-md text-light-on-surface-variant"
                    >
                      <span>{header}</span>
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-light-outline">
                {rows.map((lead) => (
                  <tr
                    key={lead.id}
                    className="hover:bg-light-surface-container transition-colors duration-state-change"
                  >
                    <td className="px-md py-md">
                      <input
                        type="checkbox"
                        aria-label={`Select ${lead.name}`}
                        checked={selected.has(lead.id)}
                        onChange={() => toggleRow(lead.id)}
                        className={checkboxClass}
                      />
                    </td>
                    <td className="px-md py-md font-label text-label-lg text-light-on-surface">
                      {lead.name}
                    </td>
                    <td className={rowCell}>{lead.company}</td>
                    <td className={rowCellMuted}>{lead.email}</td>
                    <td className="px-md py-md">
                      <StatusPill status={lead.status} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        {mobile && (
          <div className="flex flex-col divide-y divide-light-outline">
            {rows.map((lead) => (
              <div key={lead.id} className="px-md py-md flex items-start gap-sm">
                <input
                  type="checkbox"
                  aria-label={`Select ${lead.name}`}
                  checked={selected.has(lead.id)}
                  onChange={() => toggleRow(lead.id)}
                  className={`mt-xs ${checkboxClass}`}
                />
                <div className="flex-1 min-w-0">
                  <div className="font-label text-label-lg text-light-on-surface">{lead.name}</div>
                  <div className="font-body text-body-sm text-light-on-surface-variant mt-xs">
                    {[lead.company, lead.email].filter(Boolean).join(' · ') || 'No details yet'}
                  </div>
                  <div className="mt-xs">
                    <StatusPill status={lead.status} />
                  </div>
                </div>
              </div>
            ))}
          </div>
        )}

        <PaginationFooter
          page={page}
          pageSize={envelope?.pageSize ?? 10}
          total={envelope?.total ?? 0}
          totalPages={envelope?.totalPages ?? 1}
          onNavigate={(target) => void load(target)}
        />
      </div>
    </div>
  );
}

function matchesFilter(
  lead: { name: string; company: string; email: string },
  filter: string,
): boolean {
  const query = filter.trim().toLowerCase();
  if (!query) {
    return true;
  }

  return `${lead.name} ${lead.company} ${lead.email}`.toLowerCase().includes(query);
}

/** Status pill per the design: semantic container colors for known states. */
function StatusPill({ status }: { status?: string }) {
  if (!status) {
    return <span className="font-body text-body-md text-light-on-surface-variant">—</span>;
  }
  const tone =
    statusPill[status.toLowerCase()] ?? 'bg-light-surface-container text-light-on-surface';

  return (
    <span
      className={`inline-flex items-center px-sm py-xs rounded-full font-label text-label-md ${tone}`}
    >
      {status}
    </span>
  );
}

/** The design's footer: "Showing X-Y of Z" plus Previous/Next. */
function PaginationFooter({
  page,
  pageSize,
  total,
  totalPages,
  onNavigate,
}: {
  page: number;
  pageSize: number;
  total: number;
  totalPages: number;
  onNavigate: (page: number) => void;
}) {
  const first = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const last = Math.min(page * pageSize, total);

  return (
    <nav
      aria-label="Leads pagination"
      className="flex items-center justify-between px-md py-md border-t border-light-outline bg-light-surface"
    >
      <span
        className="font-body text-body-sm text-light-on-surface-variant tabular-nums"
        aria-live="polite"
      >
        Showing {first}-{last} of {total}
      </span>
      <div className="flex items-center gap-sm">
        <button
          type="button"
          aria-label="Previous page"
          disabled={page <= 1}
          onClick={() => onNavigate(page - 1)}
          className="h-[32px] px-md rounded-sm border border-light-outline bg-light-surface text-light-on-surface font-label text-label-md hover:bg-light-surface-container disabled:bg-light-surface-container disabled:text-light-on-surface-variant disabled:cursor-not-allowed transition-colors duration-state-change"
        >
          Previous
        </button>
        <button
          type="button"
          aria-label="Next page"
          disabled={page >= totalPages}
          onClick={() => onNavigate(page + 1)}
          className="h-[32px] px-md rounded-sm border border-light-outline bg-light-surface text-light-on-surface font-label text-label-md hover:bg-light-surface-container disabled:bg-light-surface-container disabled:text-light-on-surface-variant disabled:cursor-not-allowed transition-colors duration-state-change"
        >
          Next
        </button>
      </div>
    </nav>
  );
}

function LoadingSkeleton() {
  return (
    <div className="flex flex-col gap-md" role="status" aria-live="polite">
      <span className="font-body text-body-sm text-light-on-surface-variant sr-only">
        Loading leads
      </span>
      <div className="h-6 w-1/3 bg-light-surface-container rounded-sm animate-pulse" aria-hidden />
      <div className="h-6 w-2/3 bg-light-surface-container rounded-sm animate-pulse" aria-hidden />
      <div className="h-6 w-1/2 bg-light-surface-container rounded-sm animate-pulse" aria-hidden />
    </div>
  );
}

function EmptyState({ onImport }: { onImport: () => void }) {
  return (
    <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center justify-center gap-md text-center">
      <Icon name="folder" className="w-[32px] h-[32px] text-light-on-surface-variant" />
      <p className="font-body text-body-md text-light-on-surface">
        No leads yet. Import a CSV or add your first lead to see it here.
      </p>
      <button
        type="button"
        onClick={onImport}
        className="inline-flex items-center justify-center gap-sm h-[40px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-lg hover:opacity-90 transition-opacity duration-state-change"
      >
        <Icon name="add" className="w-[18px] h-[18px]" />
        Add leads
      </button>
    </div>
  );
}

function ErrorState({ page, onRetry }: { page: number; onRetry: () => void }) {
  return (
    <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center justify-center gap-md text-center">
      <Icon name="warning" className="w-[32px] h-[32px] text-error" />
      <p className="font-body text-body-md text-light-on-surface">
        Something went wrong loading page {page}. Your data is safe — please retry.
      </p>
      <button
        type="button"
        onClick={onRetry}
        className="inline-flex items-center justify-center gap-sm h-[40px] px-md rounded-sm border border-light-outline bg-light-surface text-light-on-surface font-label text-label-lg hover:bg-light-surface-container transition-colors duration-state-change"
      >
        <Icon name="refresh" className="w-[18px] h-[18px]" />
        Retry
      </button>
    </div>
  );
}
