'use client';

import { ContactsView } from '@/components/crm/ContactsView';
import { AppShell } from '@/components/AppShell';

/**
 * Contacts workspace (Day-3 CRM flagship): the people directory with the
 * company picker in the Add Contact modal.
 */
export default function ContactsPage() {
  return (
    <AppShell>
      <main className="flex-1 p-lg flex flex-col gap-lg">
        <div className="flex flex-col gap-xs">
          <h1 className="font-headline text-headline-lg text-light-on-background">Contacts</h1>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            The people behind the accounts — emails, titles, and context.
          </p>
        </div>
        <ContactsView />
      </main>
    </AppShell>
  );
}
