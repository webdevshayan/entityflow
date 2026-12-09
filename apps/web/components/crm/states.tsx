'use client';

import { useEffect, useState } from 'react';

import { Icon } from '@/components/icons';

/**
 * Shared data-state surfaces for the CRM views (loading / empty / error),
 * matching the LeadsDashboard's state family so every screen behaves the
 * same way a user expects. ResponsiveList is the one responsive list
 * primitive every CRM list view renders.
 *
 * The table/card switch is driven by useIsMobile (matchMedia on the 640px
 * boundary), not by CSS display toggles: the DOM carries exactly one copy of
 * the rows at any width, so screen readers never walk a duplicate list and
 * no page ever ships two live regions for the same data.
 */

export function useIsMobile(breakpointPx = 639): boolean {
  const [mobile, setMobile] = useState(false);

  useEffect(() => {
    const mq = window.matchMedia?.(`(max-width: ${breakpointPx}px)`);
    if (!mq) {
      return;
    }
    const update = () => setMobile(mq.matches);
    update();
    mq.addEventListener?.('change', update);

    return () => {
      mq.removeEventListener?.('change', update);
    };
  }, [breakpointPx]);

  return mobile;
}

export function CrmLoading({ label }: { label: string }) {
  return (
    <div
      className="w-full bg-light-surface border border-light-outline rounded p-lg flex flex-col gap-sm"
      role="status"
      aria-live="polite"
    >
      <div className="flex items-center gap-sm font-label text-label-md text-light-on-surface-variant">
        <Icon name="progress_activity" className="w-[16px] h-[16px] animate-spin" />
        <span>Loading {label}…</span>
      </div>
      <div className="h-[12px] w-2/3 rounded bg-light-surface-container animate-pulse" />
      <div className="h-[12px] w-1/2 rounded bg-light-surface-container animate-pulse" />
    </div>
  );
}

export function CrmEmpty({ message, hint }: { message: string; hint?: string }) {
  return (
    <div className="w-full bg-light-surface border border-light-outline rounded p-lg flex flex-col items-center gap-sm text-center">
      <Icon name="folder" className="w-[24px] h-[24px] text-light-on-surface-variant" />
      <p className="font-body text-body-md text-light-on-surface">{message}</p>
      {hint && <p className="font-body text-body-sm text-light-on-surface-variant">{hint}</p>}
    </div>
  );
}

export function CrmError({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div
      className="w-full bg-light-surface border border-light-outline rounded p-lg flex flex-col items-start gap-sm"
      role="alert"
    >
      <div className="flex items-center gap-sm font-body text-body-md text-error">
        <Icon name="error" className="w-[18px] h-[18px]" />
        <span>{message}</span>
      </div>
      {onRetry && (
        <button
          type="button"
          onClick={onRetry}
          className="inline-flex items-center gap-sm h-[32px] px-md rounded-sm border border-light-outline bg-light-surface text-light-on-surface font-label text-label-md hover:bg-light-surface-container transition-colors duration-state-change"
        >
          <Icon name="refresh" className="w-[16px] h-[16px]" />
          Retry
        </button>
      )}
    </div>
  );
}

export const cellBase = 'px-md py-md font-body text-body-md text-light-on-surface';
export const cellMuted = 'px-md py-md font-body text-body-md text-light-on-surface-variant';

export function ResponsiveList({
  headers,
  table,
  cards,
  footer,
}: {
  headers: string[];
  table: React.ReactNode;
  cards: React.ReactNode;
  footer?: React.ReactNode;
}) {
  const mobile = useIsMobile();

  return (
    <div className="w-full bg-light-surface border border-light-outline rounded overflow-hidden">
      {!mobile && (
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left">
            <caption className="sr-only">{headers.join(', ')}</caption>
            <thead>
              <tr className="border-b border-light-outline bg-light-background">
                {headers.map((header) => (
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
            {table}
          </table>
        </div>
      )}
      {mobile && <div className="flex flex-col divide-y divide-light-outline">{cards}</div>}
      {footer}
    </div>
  );
}

/** Pagination footer shared by the CRM list views (mirrors the leads one). */
export function ListFooter({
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
  onNavigate: (target: number) => void;
}) {
  const from = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const to = Math.min(total, page * pageSize);

  return (
    <div className="flex items-center justify-between px-md py-sm border-t border-light-outline bg-light-background">
      <span className="font-label text-label-md text-light-on-surface-variant tabular-nums">
        Showing {from}-{to} of {total}
      </span>
      <div className="flex items-center gap-xs">
        <button
          type="button"
          aria-label="Previous page"
          disabled={page <= 1}
          onClick={() => onNavigate(page - 1)}
          className="p-sm rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container disabled:opacity-40 transition-colors duration-state-change"
        >
          <Icon name="arrow_back" className="w-[16px] h-[16px]" />
        </button>
        <span className="font-label text-label-md text-light-on-surface tabular-nums">
          {page} / {totalPages}
        </span>
        <button
          type="button"
          aria-label="Next page"
          disabled={page >= totalPages}
          onClick={() => onNavigate(page + 1)}
          className="p-sm rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container disabled:opacity-40 transition-colors duration-state-change"
        >
          <Icon name="expand_more" className="w-[16px] h-[16px] -rotate-90" />
        </button>
      </div>
    </div>
  );
}
