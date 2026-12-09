'use client';

import { useState } from 'react';
import Link from 'next/link';

import { AppShell } from '@/components/AppShell';
import { ContactsDashboard } from '@/components/ContactsDashboard';
import { Icon } from '@/components/icons';

/**
 * The contacts workspace: the tenant's people inside the app shell, with a
 * client-side filter in the top bar and the create dialog one tap away.
 */
export default function ContactsPage() {
  const [query, setQuery] = useState('');

  return (
    <AppShell
      searchSlot={
        <label className="relative items-center w-full max-w-md hidden sm:flex">
          <span className="sr-only">Filter contacts</span>
          <Icon
            name="search"
            className="w-[18px] h-[18px] text-light-on-surface-variant absolute left-md pointer-events-none"
          />
          <input
            type="search"
            placeholder="Filter contacts..."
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
              href="/companies"
              className="font-label text-label-md text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
            >
              Companies
            </Link>
            <span aria-hidden>/</span>
            <span className="font-label text-label-md text-light-on-surface">Contacts</span>
          </nav>
          <h1 className="font-headline text-headline-lg text-light-on-background">Contacts</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            People behind the accounts — calls, emails, and check-ins land on their activity feeds.
          </p>
        </div>

        <ContactsDashboard filter={query} />
      </main>
    </AppShell>
  );
}
