'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState } from 'react';

import { getContact, listCompanies, type Company, type Contact } from '@/lib/crm';

import { ActivityFeed } from '@/components/ActivityFeed';
import { primaryButtonClass } from '@/components/Modal';
import { Icon } from '@/components/icons';

/**
 * Contact detail (GET /api/contacts/{id}): the person's fields, the
 * company they belong to, and the per-entity activity feed. Unknown or
 * foreign ids surface a not-found state (the API answers 404).
 */
export function ContactDetail({ id }: { id: string }) {
  const [contact, setContact] = useState<Contact | null>(null);
  const [company, setCompany] = useState<Company | null>(null);
  const [status, setStatus] = useState<'loading' | 'ready' | 'not-found' | 'error'>('loading');

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      const record = await getContact(id);
      setContact(record);
      if (record.company_id) {
        // A missing or foreign company must not fail the whole page.
        setCompany(
          await listCompanies().then(
            (envelope) => envelope.data.find((row) => row.id === record.company_id) ?? null,
          ),
        );
      }
      setStatus('ready');
    } catch (err) {
      setStatus(err instanceof Error && err.message === 'not_found' ? 'not-found' : 'error');
    }
  }, [id]);

  useEffect(() => {
    void load();
  }, [load]);

  if (status === 'loading') {
    return (
      <div className="flex flex-col gap-md" role="status" aria-live="polite">
        <span className="sr-only">Loading contact</span>
        <div
          className="h-24 w-full bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
        <div
          className="h-24 w-2/3 bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
      </div>
    );
  }
  if (status === 'not-found') {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-light-on-surface-variant" />
        <p className="font-body text-body-md text-light-on-surface">
          This contact does not exist or is not yours.
        </p>
        <Link href="/contacts" className={primaryButtonClass}>
          Back to contacts
        </Link>
      </div>
    );
  }
  if (status === 'error' || !contact) {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-error" />
        <p className="font-body text-body-md text-light-on-surface">
          Something went wrong loading this contact. Please retry.
        </p>
        <button type="button" onClick={() => void load()} className={primaryButtonClass}>
          <Icon name="refresh" className="w-[18px] h-[18px]" />
          Retry
        </button>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-lg min-w-0">
      <section
        aria-label="Contact record"
        className="bg-light-surface border border-light-outline rounded p-md flex flex-col gap-md"
      >
        <div className="min-w-0">
          <h2 className="font-headline text-headline-md text-light-on-surface break-words">
            {contact.name}
          </h2>
          <p className="font-body text-body-sm text-light-on-surface-variant">
            {contact.title || '—'}
          </p>
        </div>
        <dl className="grid grid-cols-1 sm:grid-cols-3 gap-md">
          <div className="flex flex-col gap-xs min-w-0">
            <dt className="font-label text-label-md text-light-on-surface-variant">Email</dt>
            <dd className="font-body text-body-md text-light-on-surface truncate">
              {contact.email || '—'}
            </dd>
          </div>
          <div className="flex flex-col gap-xs min-w-0">
            <dt className="font-label text-label-md text-light-on-surface-variant">Phone</dt>
            <dd className="font-body text-body-md text-light-on-surface truncate">
              {contact.phone || '—'}
            </dd>
          </div>
          <div className="flex flex-col gap-xs min-w-0">
            <dt className="font-label text-label-md text-light-on-surface-variant">Company</dt>
            <dd className="font-body text-body-md text-light-on-surface truncate">
              {contact.company_id ? (
                <Link
                  href={`/companies/${contact.company_id}`}
                  className="hover:underline underline-offset-2"
                >
                  {company?.name ?? 'View company'}
                </Link>
              ) : (
                '—'
              )}
            </dd>
          </div>
        </dl>
      </section>

      <section aria-label="Contact activity" className="flex flex-col gap-md min-w-0">
        <h2 className="font-headline text-headline-md text-light-on-surface">Activity</h2>
        <ActivityFeed entityType="contact" entityId={id} />
      </section>
    </div>
  );
}
