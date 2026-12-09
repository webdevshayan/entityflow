'use client';

import { DealsBoard } from '@/components/crm/DealsBoard';
import { AppShell } from '@/components/AppShell';

/**
 * Deals workspace (Day-3 CRM flagship): the kanban pipeline with stall
 * badges and stage moves that re-stamp the API's stage-entry timestamps.
 */
export default function DealsPage() {
  return (
    <AppShell>
      <main className="flex-1 p-lg flex flex-col gap-lg">
        <div className="flex flex-col gap-xs">
          <h1 className="font-headline text-headline-lg text-light-on-background">Deals</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            The pipeline. Stalled cards flag themselves — the agent layer watches the same timers.
          </p>
        </div>
        <DealsBoard />
      </main>
    </AppShell>
  );
}
