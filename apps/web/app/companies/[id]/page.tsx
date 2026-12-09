'use client';

import { use } from 'react';
import Link from 'next/link';

import { AppShell } from '@/components/AppShell';
import { CompanyDetail } from '@/components/CompanyDetail';

/**
 * Company detail route: the record, its contacts and deals, and its
 * activity feed, inside the app shell. `params.id` comes from the path —
 * the detail component owns the data fetching and the 404 state.
 */
export default function CompanyDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = use(params);
  return (
    <AppShell>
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
            <span className="font-label text-label-md text-light-on-surface">Detail</span>
          </nav>
          <h1 className="font-headline text-headline-lg text-light-on-background">Company</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            The account record — contacts, pipeline, and every logged touch in one place.
          </p>
        </div>

        <CompanyDetail id={id} />
      </main>
    </AppShell>
  );
}
