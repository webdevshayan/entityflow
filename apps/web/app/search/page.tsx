'use client';

import { Suspense, useEffect, useState } from 'react';
import { useSearchParams } from 'next/navigation';

import { globalSearch } from '@/lib/crm';

import { CrmError, CrmLoading } from '@/components/crm/states';
import { SearchResultsView } from '@/components/crm/SearchResultsView';
import { AppShell } from '@/components/AppShell';

/**
 * Global search workspace: renders the grouped fan-out from GET /api/search
 * for the ?q= the top bar search dispatches. useSearchParams reads under a
 * Suspense boundary (Next.js contract for client pages reading the URL).
 */
function SearchBody() {
  const params = useSearchParams();
  const query = (params.get('q') ?? '').trim();
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [results, setResults] = useState<Awaited<ReturnType<typeof globalSearch>> | null>(null);

  useEffect(() => {
    let cancelled = false;
    setStatus('loading');
    globalSearch(query)
      .then((found) => {
        if (!cancelled) {
          setResults(found);
          setStatus('ready');
        }
      })
      .catch(() => {
        if (!cancelled) {
          setStatus('error');
        }
      });

    return () => {
      cancelled = true;
    };
  }, [query]);

  return (
    <div className="flex flex-col gap-md">
      {status === 'loading' && <CrmLoading label="results" />}
      {status === 'error' && (
        <CrmError message="Search could not run — check your connection, then reload." />
      )}
      {status === 'ready' && results && (
        <SearchResultsView query={query} results={results.results} total={results.total} />
      )}
    </div>
  );
}

export default function SearchPage() {
  return (
    <AppShell>
      <main className="flex-1 p-lg flex flex-col gap-lg">
        <div className="flex flex-col gap-xs">
          <h1 className="font-headline text-headline-lg text-light-on-background">Search</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            One query across leads, companies, contacts, deals, and tasks.
          </p>
        </div>
        <Suspense fallback={<CrmLoading label="results" />}>
          <SearchBody />
        </Suspense>
      </main>
    </AppShell>
  );
}
