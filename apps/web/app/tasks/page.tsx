'use client';

import Link from 'next/link';

import { AppShell } from '@/components/AppShell';
import { TasksDashboard } from '@/components/TasksDashboard';

/**
 * The tasks workspace: every call, email, and note in one place, with
 * server-side status/type filters. Detail pages carry the per-entity feeds;
 * this page carries the whole-tenant queue.
 */
export default function TasksPage() {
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
            <span className="font-label text-label-md text-light-on-surface">Tasks</span>
          </nav>
          <h1 className="font-headline text-headline-lg text-light-on-background">Tasks</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            Calls, emails, and notes across every record — the follow-up queue the agents also write
            to.
          </p>
        </div>

        <TasksDashboard />
      </main>
    </AppShell>
  );
}
