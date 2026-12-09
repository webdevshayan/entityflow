'use client';

import { useSearchParams } from 'next/navigation';
import { useCallback, useEffect, useState } from 'react';

import { globalSearch, type SearchResults } from '@/lib/search';

import { primaryButtonClass } from '@/components/Modal';
import { Icon } from '@/components/icons';

/**
 * Global search results (GET /api/search?q=): one query spans leads,
 * companies, contacts, deals, and tasks, each group capped at five hits.
 * Every hit links straight to the owning surface, and the query rides the
 * URL (?q=) so results are shareable and the browser back button works.
 */

const GROUPS: Array<{ key: keyof Omit<SearchResults, 'total'>; title: string }> = [
  { key: 'leads', title: 'Leads' },
  { key: 'companies', title: 'Companies' },
  { key: 'contacts', title: 'Contacts' },
  { key: 'deals', title: 'Deals' },
  { key: 'tasks', title: 'Tasks' },
];

const GROUP_ICONS = {
  leads: 'group',
  companies: 'folder',
  contacts: 'group',
  deals: 'join_full',
  tasks: 'check_circle',
} as const;

const EMPTY: SearchResults = {
  leads: [],
  companies: [],
  contacts: [],
  deals: [],
  tasks: [],
  total: 0,
};

export function SearchResultsView() {
  const params = useSearchParams();
  const query = params.get('q')?.trim() ?? '';
  const [results, setResults] = useState<SearchResults>(EMPTY);
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');

  const run = useCallback(async (needle: string) => {
    if (!needle) {
      setResults(EMPTY);
      setStatus('ready');

      return;
    }
    setStatus('loading');
    try {
      setResults(await globalSearch(needle));
      setStatus('ready');
    } catch {
      setStatus('error');
    }
  }, []);

  useEffect(() => {
    void run(query);
  }, [run, query]);

  if (!query) {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="search" className="w-[32px] h-[32px] text-light-on-surface-variant" />
        <p className="font-body text-body-md text-light-on-surface">
          Type a query in the search bar above to find leads, companies, contacts, deals, and tasks.
        </p>
      </div>
    );
  }

  if (status === 'loading') {
    return (
      <div className="flex flex-col gap-md" role="status" aria-live="polite">
        <span className="sr-only">Searching</span>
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

  if (status === 'error') {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-error" />
        <p className="font-body text-body-md text-light-on-surface">
          The search could not complete. Please retry.
        </p>
        <button type="button" onClick={() => void run(query)} className={primaryButtonClass}>
          <Icon name="refresh" className="w-[18px] h-[18px]" />
          Retry
        </button>
      </div>
    );
  }

  if (results.total === 0) {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="search" className="w-[32px] h-[32px] text-light-on-surface-variant" />
        <p className="font-body text-body-md text-light-on-surface">
          No matches for “{query}” across leads, companies, contacts, deals, or tasks.
        </p>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-md" aria-live="polite">
      <p className="font-body text-body-sm text-light-on-surface-variant" role="status">
        {results.total} result{results.total === 1 ? '' : 's'} for “{query}”
      </p>
      {GROUPS.map((group) => {
        const hits = results[group.key];
        if (!hits || hits.length === 0) {
          return null;
        }

        return (
          <section
            key={group.key}
            aria-label={`${group.title} results`}
            className="bg-light-surface border border-light-outline rounded"
          >
            <header className="flex items-center gap-sm px-md py-sm border-b border-light-outline">
              <Icon
                name={GROUP_ICONS[group.key]}
                className="w-[18px] h-[18px] text-light-on-surface-variant"
              />
              <h2 className="font-label text-label-lg text-light-on-surface">{group.title}</h2>
              <span className="font-label text-label-md text-light-on-surface-variant tabular-nums">
                {hits.length}
              </span>
            </header>
            <ul className="divide-y divide-light-outline">
              {hits.map((hit) => (
                <li key={hit.id}>
                  <a
                    href={hit.href}
                    className="flex items-center justify-between gap-md px-md py-sm hover:bg-light-surface-container transition-colors duration-state-change"
                  >
                    <span className="min-w-0">
                      <span className="block font-body text-body-md text-light-on-surface truncate">
                        {hit.name}
                      </span>
                      {hit.subtitle && (
                        <span className="block font-body text-body-sm text-light-on-surface-variant truncate">
                          {hit.subtitle}
                        </span>
                      )}
                    </span>
                    <Icon
                      name="arrow_back"
                      className="w-[14px] h-[14px] rotate-180 text-light-on-surface-variant shrink-0"
                    />
                  </a>
                </li>
              ))}
            </ul>
          </section>
        );
      })}
    </div>
  );
}
