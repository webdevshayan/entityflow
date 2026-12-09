'use client';

import Link from 'next/link';
import { useParams } from 'next/navigation';
import { useEffect, useState } from 'react';

import {
  fetchActivities,
  fetchCompanies,
  fetchContacts,
  type Company,
  type Contact,
} from '@/lib/crm';

import { CrmError, CrmLoading } from '@/components/crm/states';
import { AppShell } from '@/components/AppShell';
import { Icon } from '@/components/icons';

type Status = 'loading' | 'ready' | 'error';

/**
 * Contact detail page: the stored profile, the parent company link, and the
 * contact's slice of the activity feed.
 */
export default function ContactDetailPage() {
  const params = useParams<{ id: string }>();
  const id = params?.id ?? '';
  const [status, setStatus] = useState<Status>('loading');
  const [contact, setContact] = useState<Contact | null>(null);
  const [company, setCompany] = useState<Company | null>(null);

  useEffect(() => {
    let cancelled = false;
    setStatus('loading');
    Promise.all([fetchContacts(1, 100), fetchCompanies(1, 100), fetchActivities(1, 100)])
      .then(([contactEnvelope, companyEnvelope]) => {
        if (cancelled) {
          return;
        }
        const found = contactEnvelope.data.find((row) => row.id === id) ?? null;
        setContact(found);
        setCompany(
          found?.company_id
            ? (companyEnvelope.data.find((row) => row.id === found.company_id) ?? null)
            : null,
        );
        setStatus('ready');
      })
      .catch(() => {
        if (!cancelled) {
          setStatus('error');
        }
      });

    return () => {
      cancelled = true;
    };
  }, [id]);

  return (
    <AppShell>
      <main className="flex-1 p-lg flex flex-col gap-lg">
        <Link
          href="/contacts"
          className="inline-flex items-center gap-sm font-label text-label-md text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
        >
          <Icon name="arrow_back" className="w-[16px] h-[16px]" />
          Back to contacts
        </Link>

        {status === 'loading' && <CrmLoading label="contact" />}
        {status === 'error' && (
          <CrmError message="The contact could not load — check your connection, then reload." />
        )}
        {status === 'ready' && !contact && (
          <CrmError message="That contact does not exist in your tenant." />
        )}
        {status === 'ready' && contact && (
          <>
            <div className="flex flex-col gap-xs">
              <h1 className="font-headline text-headline-lg text-light-on-background">
                {contact.name}
              </h1>
              <p className="font-body text-body-sm text-light-on-surface-variant">
                {[contact.title, contact.email].filter(Boolean).join(' · ') || 'No details yet'}
              </p>
            </div>

            <section
              className="grid grid-cols-1 md:grid-cols-2 gap-md"
              aria-label="Contact details"
            >
              <div className="bg-light-surface border border-light-outline rounded p-md flex flex-col gap-sm">
                <h2 className="font-label text-label-lg text-light-on-surface">Profile</h2>
                <ProfileRow label="Email" value={contact.email} />
                <ProfileRow label="Title" value={contact.title} />
                <ProfileRow label="Notes" value={contact.notes} />
              </div>
              <div className="bg-light-surface border border-light-outline rounded p-md flex flex-col gap-sm">
                <h2 className="font-label text-label-lg text-light-on-surface">Company</h2>
                {company ? (
                  <Link
                    href={`/companies/${company.id}`}
                    className="font-body text-body-md text-light-on-surface hover:underline rounded-sm"
                  >
                    {company.name}
                  </Link>
                ) : (
                  <p className="font-body text-body-md text-light-on-surface-variant">
                    No company attached.
                  </p>
                )}
              </div>
            </section>

            <section className="flex flex-col gap-sm" aria-label="Contact activity">
              <h2 className="font-label text-label-lg text-light-on-surface">Activity</h2>
              <ActivityList entityId={id} />
            </section>
          </>
        )}
      </main>
    </AppShell>
  );
}

function ProfileRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex flex-col gap-xs">
      <span className="font-label text-label-md text-light-on-surface-variant">{label}</span>
      <span className="font-body text-body-md text-light-on-surface break-words">
        {value || '—'}
      </span>
    </div>
  );
}

function ActivityList({ entityId }: { entityId: string }) {
  const [rows, setRows] = useState<Array<{
    id: string;
    kind: string;
    message: string;
    created_at: string;
    entity_id: string;
  }> | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let cancelled = false;
    fetchActivities(1, 100)
      .then((envelope) => {
        if (!cancelled) {
          setRows(envelope.data.filter((row) => row.entity_id === entityId));
        }
      })
      .catch(() => {
        if (!cancelled) {
          setFailed(true);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [entityId]);

  if (failed) {
    return <CrmError message="The activity feed could not load." />;
  }
  if (!rows) {
    return <CrmLoading label="activity" />;
  }
  if (rows.length === 0) {
    return (
      <p className="font-body text-body-md text-light-on-surface-variant">
        No activity for this contact yet.
      </p>
    );
  }

  return (
    <ol className="w-full bg-light-surface border border-light-outline rounded divide-y divide-light-outline overflow-hidden">
      {rows.map((row) => (
        <li key={row.id} className="px-md py-md">
          <p className="font-body text-body-md text-light-on-surface">{row.message}</p>
          <p className="font-label text-label-md text-light-on-surface-variant mt-xs">{row.kind}</p>
        </li>
      ))}
    </ol>
  );
}
