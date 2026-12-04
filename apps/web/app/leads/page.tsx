'use client';

import { useRouter } from 'next/navigation';
import { useState } from 'react';

import { AppShell } from '@/components/AppShell';
import { AddLeadModal } from '@/components/AddLeadModal';
import ChatDrawer from '@/components/ChatDrawer';
import { LeadsDashboard } from '@/components/LeadsDashboard';

/**
 * The leads workspace (issue #42, `entityflow_leads_dashboard`): the app
 * shell with search + Add Lead + avatar menu, the redesigned dashboard, and
 * the AI assistant drawer one toggle away. The search query filters the
 * loaded page client-side, exactly like the design's top-bar search.
 */
export default function LeadsPage() {
  const router = useRouter();
  const [query, setQuery] = useState('');
  const [adding, setAdding] = useState(false);
  const [assistantOpen, setAssistantOpen] = useState(false);

  return (
    <AppShell
      searchSlot={
        <label className="relative flex items-center w-full max-w-md">
          <span className="sr-only">Search leads</span>
          <span
            aria-hidden="true"
            className="material-symbols-outlined text-[18px] text-light-on-surface-variant absolute left-md pointer-events-none"
          >
            search
          </span>
          <input
            type="search"
            placeholder="Search leads, companies, or emails..."
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            className="h-[40px] w-full pl-[40px] pr-md rounded-sm bg-light-background text-light-on-surface placeholder:text-light-on-surface-variant border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change"
          />
        </label>
      }
      actionsSlot={
        <>
          <button
            type="button"
            onClick={() => setAdding(true)}
            className="inline-flex items-center justify-center gap-sm h-[40px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-lg hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-light-primary focus-visible:ring-offset-2 transition-opacity duration-state-change"
          >
            <span className="material-symbols-outlined text-[18px]" aria-hidden="true">
              add
            </span>
            Add Lead
          </button>
          <button
            type="button"
            aria-label="Open AI Assistant"
            onClick={() => setAssistantOpen(true)}
            className="inline-flex items-center justify-center w-[40px] h-[40px] rounded-sm border border-light-outline bg-light-surface text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
          >
            <span className="material-symbols-outlined text-[18px]" aria-hidden="true">
              support_agent
            </span>
          </button>
        </>
      }
    >
      <main className="flex-1 p-lg flex flex-col gap-lg">
        <div className="flex items-center justify-between">
          <div className="flex flex-col gap-xs">
            <h1 className="font-headline text-headline-lg text-light-on-background">Leads</h1>
            <p className="font-body text-body-sm text-light-on-surface-variant">
              Manage resolved contacts, pending enrichments, and duplicate alerts.
            </p>
          </div>
        </div>

        <LeadsDashboard filter={query} />
      </main>

      {adding && (
        <AddLeadModal onClose={() => setAdding(false)} onCreated={() => router.refresh()} />
      )}
      {assistantOpen && <ChatDrawer onClose={() => setAssistantOpen(false)} />}
    </AppShell>
  );
}
