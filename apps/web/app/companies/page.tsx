'use client';

import { CompaniesView } from '@/components/crm/CompaniesView';
import { AppShell } from '@/components/AppShell';

/**
 * Companies workspace (Day-3 CRM flagship): the account directory with the
 * Add Company modal and detail-page links.
 */
export default function CompaniesPage() {
  return (
    <AppShell>
      <main className="flex-1 p-lg flex flex-col gap-lg">
        <div className="flex flex-col gap-xs">
          <h1 className="font-headline text-headline-lg text-light-on-background">Companies</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            Accounts that contacts hang off and deals close against.
          </p>
        </div>
        <CompaniesView />
      </main>
    </AppShell>
  );
}
