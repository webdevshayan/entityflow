'use client';

import Link from 'next/link';
import { useParams } from 'next/navigation';
import { useEffect, useState } from 'react';

import { fetchActivities } from '@/lib/crm';
import { fetchCompanies, fetchContacts, type Company, type Contact } from '@/lib/crm';

import { CrmError, CrmLoading } from '@/components/crm/states';
import { AppShell } from '@/components/AppShell';
import { Icon } from '@/components/icons';

type Status = 'loading' | 'ready' | 'error';

/**
 * Company detail page: the stored profile, its contacts (via the API's
 * company_id filter), and its slice of the activity feed — everything the
 * detail surface shows is data the API actually returned.
 */
export default function CompanyDetailPage() {
  const params = useParams<{ id: string }>();
  const id = params?.id ?? '';
  const [status, setStatus] = useState<Status>('loading');
  const [company, setCompany] = useState<Company | null>(null);
  const [contacts, setContacts] = useState<Contact[]>([]);
  const [activityIds, setActivityIds] = useState<string[]>([]);

  useEffect(() => {
    let cancelled = false;
    setStatus('loading');
    Promise.all([fetchCompanies(1, 100), fetchContacts(1, 100, id), fetchActivities(1, 100)])
      .then(([companyEnvelope, contactEnvelope, activityEnvelope]) => {
        if (cancelled) {
          return;
        }
        setCompany(companyEnvelope.data.find((row) => row.id === id) ?? null);
        setContacts(contactEnvelope.data);
        setActivityIds(
          activityEnvelope.data.filter((row) => row.entity_id === id).map((row) => row.id),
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
          href="/companies"
          className="inline-flex items-center gap-sm font-label text-label-md text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
        >
          <Icon name="arrow_back" className="w-[16px] h-[16px]" />
          Back to companies
        </Link>

        {status === 'loading' && <CrmLoading label="company" />}
        {status === 'error' && (
          <CrmError message="The company could not load — check your connection, then reload." />
        )}
        {status === 'ready' && !company && (
          <CrmError message="That company does not exist in your tenant." />
        )}
        {status === 'ready' && company && (
          <>
            <div className="flex flex-col gap-xs">
              <h1 className="font-headline text-headline-lg text-light-on-background">
                {company.name}
              </h1>
              <p className="font-body text-body-sm text-light-on-surface-variant">
                {[company.domain, company.industry, company.size && `${company.size} employees`]
                  .filter(Boolean)
                  .join(' · ') || 'No profile yet'}
              </p>
            </div>

            <section
              className="grid grid-cols-1 md:grid-cols-2 gap-md"
              aria-label="Company details"
            >
              <div className="bg-light-surface border border-light-outline rounded p-md flex flex-col gap-sm">
                <h2 className="font-label text-label-lg text-light-on-surface">Profile</h2>
                <ProfileRow label="Domain" value={company.domain} />
                <ProfileRow label="Industry" value={company.industry} />
                <ProfileRow label="Size" value={company.size} />
                <ProfileRow label="Notes" value={company.notes} />
              </div>
              <div className="bg-light-surface border border-light-outline rounded p-md flex flex-col gap-sm">
                <h2 className="font-label text-label-lg text-light-on-surface">
                  Contacts ({contacts.length})
                </h2>
                {contacts.length === 0 && (
                  <p className="font-body text-body-md text-light-on-surface-variant">
                    No contacts attached yet.
                  </p>
                )}
                {contacts.map((contact) => (
                  <Link
                    key={contact.id}
                    href={`/contacts/${contact.id}`}
                    className="font-body text-body-md text-light-on-surface hover:underline rounded-sm"
                  >
                    {contact.name}
                    <span className="text-light-on-surface-variant">
                      {' '}
                      {contact.title && `· ${contact.title}`}
                    </span>
                  </Link>
                ))}
              </div>
            </section>

            <section className="flex flex-col gap-sm" aria-label="Company activity">
              <h2 className="font-label text-label-lg text-light-on-surface">
                Activity ({activityIds.length})
              </h2>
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
        No activity for this company yet.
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
