'use client';

import { Suspense } from 'react';

import { AppShell } from '@/components/AppShell';
import { SearchResultsView } from '@/components/SearchResultsView';

/**
 * Global search results surface. The query lives in the URL (?q=) — the
 * shell's search bar, the mobile drawer path, and browser history all land
 * here. Results render inside a Suspense boundary because the view reads
 * useSearchParams, which needs one to stream during prerendering.
 */
export default function SearchPage() {
  return (
    <AppShell>
      <main className="flex-1 p-md lg:p-lg flex flex-col gap-lg min-w-0">
        <div className="flex flex-col gap-xs">
          <h1 className="font-headline text-headline-lg text-light-on-background">Search</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            One query across leads, companies, contacts, deals, and tasks.
          </p>
        </div>

        <Suspense
          fallback={
            <div className="flex flex-col gap-md" role="status" aria-live="polite">
              <span className="sr-only">Loading search</span>
              <div
                className="h-6 w-1/3 bg-light-surface-container rounded-sm animate-pulse"
                aria-hidden
              />
              <div
                className="h-6 w-2/3 bg-light-surface-container rounded-sm animate-pulse"
                aria-hidden
              />
            </div>
          }
        >
          <SearchResultsView />
        </Suspense>
      </main>
    </AppShell>
  );
}
