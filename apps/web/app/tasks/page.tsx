'use client';

import { TasksView } from '@/components/crm/TasksView';
import { AppShell } from '@/components/AppShell';

/**
 * Tasks workspace (Day-3 CRM flagship): calls, emails, notes, to-dos with
 * due dates and completion toggles wired to the API's status contract.
 */
export default function TasksPage() {
  return (
    <AppShell>
      <main className="flex-1 p-lg flex flex-col gap-lg">
        <div className="flex flex-col gap-xs">
          <h1 className="font-headline text-headline-lg text-light-on-background">Tasks</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            Calls, emails, notes, and follow-ups — completing one lands in the feed.
          </p>
        </div>
        <TasksView />
      </main>
    </AppShell>
  );
}
