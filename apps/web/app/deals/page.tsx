'use client';

import Link from 'next/link';
import { Suspense } from 'react';
import { useSearchParams } from 'next/navigation';
import { useEffect } from 'react';
import { useState } from 'react';

import { AppShell } from '@/components/AppShell';
import { DealsBoard } from '@/components/DealsBoard';
import { Icon } from '@/components/icons';

/**
 * The deals workspace: the kanban pipeline inside the app shell. Below 640px
 * the stage columns stack as full-width cards (issue #62 — no horizontal
 * scrolling region; see .ef-kanban in globals.css), and the stage move
 * buttons drive PATCH /api/deals/{id}/stage. An optional ?deal=<id> query
 * (from global search) focuses and scrolls to that card — the view that
 * reads the URL sits inside a Suspense boundary so prerendering can stream
 * it.
 */
export default function DealsPage() {
  const [query, setQuery] = useState('');

  return (
    <AppShell
      searchSlot={
        <label className="relative flex items-center w-full max-w-md">
          <span className="sr-only">Filter deals</span>
          <Icon
            name="search"
            className="w-[18px] h-[18px] text-light-on-surface-variant absolute left-md pointer-events-none"
          />
          <input
            type="search"
            placeholder="Filter deals..."
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            className="h-[40px] w-full pl-[40px] pr-md rounded-sm bg-light-background text-light-on-surface placeholder:text-light-on-surface-variant border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change"
          />
        </label>
      }
    >
      <main className="flex-1 p-md lg:p-lg flex flex-col gap-lg min-w-0">
        <div className="flex flex-col gap-xs">
          <nav aria-label="Breadcrumb" className="flex items-center gap-sm">
            <Link
              href="/companies"
              className="font-label text-label-md text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
            >
              Companies
            </Link>
            <span aria-hidden>/</span>
            <span className="font-label text-label-md text-light-on-surface">Deals</span>
          </nav>
          <h1 className="font-headline text-headline-lg text-light-on-background">Deals</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            Move opportunities through the pipeline — stage timers feed the deal-risk agent.
          </p>
        </div>

        <Suspense fallback={<DealsBoard filter={query} />}>
          <FocusedDeals filter={query} />
        </Suspense>
      </main>
    </AppShell>
  );
}

/** Reads ?deal= and focuses that card, scrolling it into view once rendered. */
function FocusedDeals({ filter }: { filter: string }) {
  const params = useSearchParams();
  const dealId = params.get('deal') ?? '';

  useEffect(() => {
    if (!dealId) {
      return;
    }
    // The board loads asynchronously; give the card a beat to mount.
    const timer = window.setTimeout(() => {
      document
        .getElementById(`deal-${CSS.escape(dealId)}`)
        ?.scrollIntoView({ block: 'nearest', inline: 'center' });
    }, 400);

    return () => window.clearTimeout(timer);
  }, [dealId]);

  return <DealsBoard filter={filter} focusDealId={dealId} />;
}
