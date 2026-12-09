'use client';

import Link from 'next/link';
import { useState } from 'react';

import { AppShell } from '@/components/AppShell';
import { CompaniesDashboard } from '@/components/CompaniesDashboard';
import { Icon } from '@/components/icons';

/**
 * The companies workspace: the CRM accounts list inside the app shell with
 * the shared global search in the top bar. The dashboard component carries
 * the table, the create dialog, and the per-row delete action.
 */
export default function CompaniesPage() {
  const [query, setQuery] = useState('');

  return (
    <AppShell
      searchSlot={
        <label className="relative items-center w-full max-w-md hidden sm:flex">
          <span className="sr-only">Filter companies</span>
          <Icon
            name="search"
            className="w-[18px] h-[18px] text-light-on-surface-variant absolute left-md pointer-events-none"
          />
          <input
            type="search"
            placeholder="Filter companies..."
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            className="h-[40px] w-full pl-[40px] pr-md rounded-sm bg-light-background text-light-on-surface placeholder:text-light-on-surface-variant border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change"
          />
        </label>
      }
    >
      <main className="flex-1 p-md lg:p-lg flex flex-col gap-lg">
        <div className="flex flex-col gap-xs">
          <nav aria-label="Breadcrumb" className="flex items-center gap-sm">
            <Link
              href="/leads"
              className="font-label text-label-md text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
            >
              Leads
            </Link>
            <span aria-hidden>/</span>
            <span className="font-label text-label-md text-light-on-surface">Companies</span>
          </nav>
          <h1 className="font-headline text-headline-lg text-light-on-background">Companies</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            Accounts and organizations — the anchor for contacts, deals, and activity.
          </p>
        </div>

        <CompaniesDashboard filter={query} />
      </main>
    </AppShell>
  );
}
