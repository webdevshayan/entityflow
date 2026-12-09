'use client';

import Link from 'next/link';

import { AppShell } from '@/components/AppShell';
import { AgentsPanel } from '@/components/AgentsPanel';

/**
 * The agents workspace: the deterministic agent registry (lead-score,
 * next-best-action, deal-risk, auto-task) inside the app shell. The panel
 * carries the trigger cards, the suggestion feed, and the persisted run log;
 * nothing here needs an LLM key — these agents run on stored data only.
 */
export default function AgentsPage() {
  return (
    <AppShell>
      <main className="flex-1 p-md lg:p-lg flex flex-col gap-lg min-w-0">
        <div className="flex flex-col gap-xs">
          <nav aria-label="Breadcrumb" className="flex items-center gap-sm">
            <Link
              href="/leads"
              className="font-label text-label-md text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
            >
              Leads
            </Link>
            <span aria-hidden>/</span>
            <span className="font-label text-label-md text-light-on-surface">Agents</span>
          </nav>
          <h1 className="font-headline text-headline-lg text-light-on-background">Agents</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            Rule-based assistants over your stored data — trigger a run, review suggestions, audit
            the log. No external AI, no keys.
          </p>
        </div>

        <AgentsPanel />
      </main>
    </AppShell>
  );
}
