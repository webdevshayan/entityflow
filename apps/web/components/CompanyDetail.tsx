'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState, type FormEvent } from 'react';

import {
  getCompany,
  listContacts,
  listDeals,
  STAGE_LABELS,
  formatValue,
  updateCompany,
  type Company,
  type Contact,
  type Deal,
} from '@/lib/crm';

import { ActivityFeed } from '@/components/ActivityFeed';
import { fieldClass, Modal, primaryButtonClass } from '@/components/Modal';
import { Icon } from '@/components/icons';

/**
 * Company detail (GET /api/companies/{id}): the record's fields with an
 * inline edit dialog (PATCH), the contacts and deals anchored to it, and
 * the per-entity activity feed (GET /api/tasks?entity_type=company&…).
 * Unknown or foreign ids surface a not-found state — the API answers 404
 * so ids are not enumerable across tenants.
 */
export function CompanyDetail({ id }: { id: string }) {
  const [company, setCompany] = useState<Company | null>(null);
  const [contacts, setContacts] = useState<Contact[]>([]);
  const [deals, setDeals] = useState<Deal[]>([]);
  const [status, setStatus] = useState<'loading' | 'ready' | 'not-found' | 'error'>('loading');
  const [editing, setEditing] = useState(false);

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      const record = await getCompany(id);
      const [contactsEnvelope, dealsEnvelope] = await Promise.all([
        listContacts({ companyId: id }),
        listDeals({ pageSize: 100 }),
      ]);
      setCompany(record);
      setContacts(contactsEnvelope.data);
      setDeals(dealsEnvelope.data.filter((deal) => deal.company_id === id));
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
        <span className="sr-only">Loading company</span>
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
          This company does not exist or is not yours.
        </p>
        <Link href="/companies" className={primaryButtonClass}>
          Back to companies
        </Link>
      </div>
    );
  }
  if (status === 'error' || !company) {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-error" />
        <p className="font-body text-body-md text-light-on-surface">
          Something went wrong loading this company. Please retry.
        </p>
        <button type="button" onClick={() => void load()} className={primaryButtonClass}>
          <Icon name="refresh" className="w-[18px] h-[18px]" />
          Retry
        </button>
      </div>
    );
  }

  const openValue = deals
    .filter((deal) => deal.stage !== 'won' && deal.stage !== 'lost')
    .reduce((sum, deal) => sum + deal.value_cents, 0);

  return (
    <div className="flex flex-col gap-lg min-w-0">
      <section
        aria-label="Company record"
        className="bg-light-surface border border-light-outline rounded p-md flex flex-col gap-md"
      >
        <div className="flex items-start justify-between gap-md">
          <div className="min-w-0">
            <h2 className="font-headline text-headline-md text-light-on-surface break-words">
              {company.name}
            </h2>
            <p className="font-body text-body-sm text-light-on-surface-variant">
              {[company.domain, company.industry].filter(Boolean).join(' · ') ||
                'No domain or industry yet'}
            </p>
          </div>
          <button type="button" onClick={() => setEditing(true)} className={primaryButtonClass}>
            <Icon name="settings" className="w-[16px] h-[16px]" />
            Edit
          </button>
        </div>
        {company.notes && (
          <p className="font-body text-body-md text-light-on-surface whitespace-pre-line break-words">
            {company.notes}
          </p>
        )}
        <dl className="grid grid-cols-1 sm:grid-cols-3 gap-md">
          <div className="flex flex-col gap-xs">
            <dt className="font-label text-label-md text-light-on-surface-variant">Contacts</dt>
            <dd className="font-body text-body-md text-light-on-surface tabular-nums">
              {contacts.length}
            </dd>
          </div>
          <div className="flex flex-col gap-xs">
            <dt className="font-label text-label-md text-light-on-surface-variant">
              Open pipeline
            </dt>
            <dd className="font-body text-body-md text-light-on-surface tabular-nums">
              {formatValue(openValue)}
            </dd>
          </div>
          <div className="flex flex-col gap-xs">
            <dt className="font-label text-label-md text-light-on-surface-variant">Created</dt>
            <dd className="font-body text-body-md text-light-on-surface">
              {company.created_at?.slice(0, 10) ?? '—'}
            </dd>
          </div>
        </dl>
      </section>

      <section aria-label="Company contacts" className="flex flex-col gap-md min-w-0">
        <h2 className="font-headline text-headline-md text-light-on-surface">Contacts</h2>
        {contacts.length === 0 ? (
          <p className="font-body text-body-md text-light-on-surface-variant">
            No contacts linked yet — add one from the contacts page.
          </p>
        ) : (
          <ul className="flex flex-col divide-y divide-light-outline bg-light-surface border border-light-outline rounded">
            {contacts.map((contact) => (
              <li key={contact.id}>
                <Link
                  href={`/contacts/${contact.id}`}
                  className="flex items-center justify-between gap-md px-md py-sm hover:bg-light-surface-container transition-colors duration-state-change"
                >
                  <span className="min-w-0">
                    <span className="block font-body text-body-md text-light-on-surface truncate">
                      {contact.name}
                    </span>
                    <span className="block font-body text-body-sm text-light-on-surface-variant truncate">
                      {[contact.title, contact.email].filter(Boolean).join(' · ') || '—'}
                    </span>
                  </span>
                  <Icon
                    name="arrow_back"
                    className="w-[14px] h-[14px] rotate-180 text-light-on-surface-variant shrink-0"
                  />
                </Link>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section aria-label="Company deals" className="flex flex-col gap-md min-w-0">
        <h2 className="font-headline text-headline-md text-light-on-surface">Deals</h2>
        {deals.length === 0 ? (
          <p className="font-body text-body-md text-light-on-surface-variant">
            No deals for this company yet — start one from the deals board.
          </p>
        ) : (
          <ul className="flex flex-col divide-y divide-light-outline bg-light-surface border border-light-outline rounded">
            {deals.map((deal) => (
              <li key={deal.id}>
                <Link
                  href={`/deals?deal=${encodeURIComponent(deal.id)}`}
                  className="flex items-center justify-between gap-md px-md py-sm hover:bg-light-surface-container transition-colors duration-state-change"
                >
                  <span className="font-body text-body-md text-light-on-surface truncate min-w-0">
                    {deal.name}
                  </span>
                  <span className="shrink-0 font-label text-label-md text-light-on-surface-variant tabular-nums">
                    {STAGE_LABELS[deal.stage]} · {formatValue(deal.value_cents)}
                  </span>
                </Link>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section aria-label="Company activity" className="flex flex-col gap-md min-w-0">
        <h2 className="font-headline text-headline-md text-light-on-surface">Activity</h2>
        <ActivityFeed entityType="company" entityId={id} />
      </section>

      {editing && (
        <EditCompanyModal
          company={company}
          onClose={() => setEditing(false)}
          onSaved={(updated) => {
            setEditing(false);
            setCompany(updated);
          }}
        />
      )}
    </div>
  );
}

function EditCompanyModal({
  company,
  onClose,
  onSaved,
}: {
  company: Company;
  onClose: () => void;
  onSaved: (company: Company) => void;
}) {
  const [name, setName] = useState(company.name);
  const [domain, setDomain] = useState(company.domain ?? '');
  const [industry, setIndustry] = useState(company.industry ?? '');
  const [notes, setNotes] = useState(company.notes ?? '');
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!name.trim() || pending) {
      return;
    }
    setPending(true);
    setError('');
    try {
      const updated = await updateCompany(company.id, {
        name: name.trim(),
        domain: domain.trim() || undefined,
        industry: industry.trim() || undefined,
        notes: notes.trim() || undefined,
      });
      onSaved(updated);
    } catch {
      setError('Could not save the company — please retry.');
      setPending(false);
    }
  };

  return (
    <Modal title="Edit company" onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-md">
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Company name</span>
          <input
            type="text"
            required
            value={name}
            onChange={(event) => setName(event.target.value)}
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Domain</span>
          <input
            type="text"
            value={domain}
            onChange={(event) => setDomain(event.target.value)}
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Industry</span>
          <input
            type="text"
            value={industry}
            onChange={(event) => setIndustry(event.target.value)}
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Notes</span>
          <textarea
            value={notes}
            onChange={(event) => setNotes(event.target.value)}
            rows={3}
            className={fieldClass}
          />
        </label>
        {error && (
          <p role="alert" className="font-body text-body-sm text-error">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-sm">
          <button
            type="button"
            onClick={onClose}
            className="font-label text-label-md text-light-on-surface-variant hover:text-light-on-surface px-md"
          >
            Cancel
          </button>
          <button type="submit" disabled={pending || !name.trim()} className={primaryButtonClass}>
            {pending ? 'Saving…' : 'Save changes'}
          </button>
        </div>
      </form>
    </Modal>
  );
}
