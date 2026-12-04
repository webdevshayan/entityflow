'use client';

import { useCallback, useEffect, useState } from 'react';

import {
  AlertTriangleIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  FolderIcon,
  PlusCircleIcon,
  RefreshIcon,
} from '@/components/icons';
import { fetchLeads, type LeadsEnvelope } from '@/lib/leads';

import styles from './LeadsDashboard.module.css';

type DashboardStatus = 'loading' | 'ready' | 'empty' | 'error';

/**
 * Main leads table view (issue #5): paginated rows from GET /api/leads with
 * loading skeleton, empty state and a recoverable error state.
 */
export function LeadsDashboard() {
  const [status, setStatus] = useState<DashboardStatus>('loading');
  const [envelope, setEnvelope] = useState<LeadsEnvelope | null>(null);
  const [page, setPage] = useState(1);

  const load = useCallback(async (target: number) => {
    setStatus('loading');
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

  if (status === 'loading') {
    return <LoadingSkeleton />;
  }
  if (status === 'empty') {
    return <EmptyState />;
  }
  if (status === 'error') {
    return <ErrorState page={page} onRetry={() => void load(page)} />;
  }
  return <LeadsTable envelope={envelope} page={page} onNavigate={(target) => void load(target)} />;
}

function LoadingSkeleton() {
  return (
    <div className={styles.skeleton} role="status" aria-live="polite">
      <span className={styles.srOnly}>Loading leads</span>
      <div className={styles.skeletonBar} aria-hidden />
      <div className={styles.skeletonBar} aria-hidden />
      <div className={styles.skeletonBar} aria-hidden />
    </div>
  );
}

function EmptyState() {
  return (
    <div className={styles.notice}>
      <FolderIcon className={styles.icon} width={32} height={32} aria-hidden />
      <p>No leads yet. Import a CSV or add your first lead to see it here.</p>
      <button className={styles.button} type="button">
        <PlusCircleIcon width={16} height={16} aria-hidden />
        Add leads
      </button>
    </div>
  );
}

function ErrorState({ page, onRetry }: { page: number; onRetry: () => void }) {
  return (
    <div className={styles.notice}>
      <AlertTriangleIcon className={styles.icon} width={32} height={32} aria-hidden />
      <p>Something went wrong loading page {page}. Your data is safe — please retry.</p>
      <button className={styles.button} type="button" onClick={onRetry}>
        <RefreshIcon width={16} height={16} aria-hidden />
        Retry
      </button>
    </div>
  );
}

function LeadsTable({
  envelope,
  page,
  onNavigate,
}: {
  envelope: LeadsEnvelope | null;
  page: number;
  onNavigate: (page: number) => void;
}) {
  const totalPages = envelope?.totalPages ?? 1;

  return (
    <div className={styles.root}>
      <div className={styles.tableWrap}>
        <table className={styles.table}>
          <caption className={styles.srOnly}>Leads for your tenant</caption>
          <thead>
            <tr>
              <th scope="col">Name</th>
              <th scope="col">Company</th>
              <th scope="col">Email</th>
              <th scope="col">Status</th>
            </tr>
          </thead>
          <tbody>
            {(envelope?.data ?? []).map((lead) => (
              <tr key={lead.id}>
                <td>{lead.name}</td>
                <td>{lead.company}</td>
                <td>{lead.email}</td>
                <td>
                  <span className={styles.badge}>{lead.status ?? '—'}</span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <nav aria-label="Leads pagination" className={styles.pagination}>
        <button
          className={styles.pageButton}
          type="button"
          aria-label="Previous page"
          disabled={page <= 1}
          onClick={() => onNavigate(page - 1)}
        >
          <ChevronLeftIcon width={16} height={16} aria-hidden />
        </button>
        <span className={styles.indicator} aria-live="polite">
          Page {page} of {totalPages}
        </span>
        <button
          className={styles.pageButton}
          type="button"
          aria-label="Next page"
          disabled={page >= totalPages}
          onClick={() => onNavigate(page + 1)}
        >
          <ChevronRightIcon width={16} height={16} aria-hidden />
        </button>
      </nav>
    </div>
  );
}
