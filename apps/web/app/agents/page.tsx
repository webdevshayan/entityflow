'use client';

import { AgentsPanel } from '@/components/crm/AgentsPanel';
import { ActivitiesFeed } from '@/components/crm/ActivitiesFeed';
import { AppShell } from '@/components/AppShell';

/**
 * Agents workspace (Day-3 CRM flagship): the deterministic agent triggers,
 * latest results, run log, and the shared activity feed underneath.
 */
export default function AgentsPage() {
  return (
    <AppShell>
      <main className="flex-1 p-lg flex flex-col gap-lg">
        <div className="flex flex-col gap-xs">
          <h1 className="font-headline text-headline-lg text-light-on-background">Agents</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            Deterministic agents over your CRM data — no LLM keys, every run logged.
          </p>
        </div>
        <AgentsPanel />
        <section className="flex flex-col gap-sm" aria-label="Activity feed">
          <h2 className="font-label text-label-lg text-light-on-surface">Activity</h2>
          <ActivitiesFeed />
        </section>
      </main>
    </AppShell>
  );
}
