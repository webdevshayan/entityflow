'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState, type FormEvent } from 'react';

import {
  createContact,
  fetchCompanies,
  fetchContacts,
  type Company,
  type Contact,
  type Envelope,
} from '@/lib/crm';

import {
  CrmEmpty,
  CrmError,
  CrmLoading,
  ListFooter,
  ResponsiveList,
  cellBase,
  cellMuted,
} from '@/components/crm/states';
import { Icon } from '@/components/icons';

type Status = 'loading' | 'ready' | 'empty' | 'error';

const fieldClasses =
  'h-[40px] w-full px-md rounded-sm bg-light-background text-light-on-surface border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change';

/**
 * Contacts view: the people directory hung off companies. The Add Contact
 * modal lists the tenant's companies so a new contact attaches to a real
 * account instead of a free-text string.
 */
export function ContactsView() {
  const [status, setStatus] = useState<Status>('loading');
  const [envelope, setEnvelope] = useState<Envelope<Contact> | null>(null);
  const [page, setPage] = useState(1);
  const [adding, setAdding] = useState(false);
  const [reloadKey, setReloadKey] = useState(0);

  const load = useCallback(async (target: number) => {
    setStatus('loading');
    try {
      const result = await fetchContacts(target);
      setPage(target);
      setEnvelope(result);
      setStatus(result.data.length === 0 && target === 1 ? 'empty' : 'ready');
    } catch {
      setStatus('error');
    }
  }, []);

  useEffect(() => {
    void load(page);
  }, [load, page, reloadKey]);

  const rows = envelope?.data ?? [];

  return (
    <div className="flex flex-col gap-md">
      <div className="flex items-center justify-between">
        <p className="font-body text-body-sm text-light-on-surface-variant tabular-nums">
          {rows.length > 0 ? `${envelope?.total ?? 0} contacts` : ''}
        </p>
        <button
          type="button"
          onClick={() => setAdding(true)}
          className="inline-flex items-center justify-center gap-sm h-[36px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-md hover:opacity-90 transition-opacity duration-state-change"
        >
          <Icon name="add" className="w-[16px] h-[16px]" />
          Add Contact
        </button>
      </div>

      {status === 'loading' && <CrmLoading label="contacts" />}
      {status === 'empty' && (
        <CrmEmpty
          message="No contacts yet."
          hint="Add the first person — contacts link to companies and deals."
        />
      )}
      {status === 'error' && (
        <CrmError
          message="Contacts could not load — check your connection, then retry."
          onRetry={() => void load(page)}
        />
      )}
      {status === 'ready' && (
        <ResponsiveList
          headers={['Name', 'Email', 'Title', 'Notes']}
          table={
            <tbody className="divide-y divide-light-outline">
              {rows.map((contact) => (
                <tr
                  key={contact.id}
                  className="hover:bg-light-surface-container transition-colors duration-state-change"
                >
                  <td className="px-md py-md font-label text-label-lg text-light-on-surface">
                    <Link
                      href={`/contacts/${contact.id}`}
                      className="hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-light-primary rounded-sm"
                    >
                      {contact.name}
                    </Link>
                  </td>
                  <td className={cellMuted}>{contact.email || '—'}</td>
                  <td className={cellBase}>{contact.title || '—'}</td>
                  <td className={cellMuted}>{contact.notes || '—'}</td>
                </tr>
              ))}
            </tbody>
          }
          cards={rows.map((contact) => (
            <Link
              key={contact.id}
              href={`/contacts/${contact.id}`}
              className="block px-md py-md hover:bg-light-surface-container transition-colors duration-state-change"
            >
              <div className="flex items-center justify-between">
                <span className="font-label text-label-lg text-light-on-surface">
                  {contact.name}
                </span>
                <Icon
                  name="arrow_upward"
                  className="w-[16px] h-[16px] text-light-on-surface-variant rotate-45"
                />
              </div>
              <div className="font-body text-body-sm text-light-on-surface-variant mt-xs">
                {[contact.title, contact.email].filter(Boolean).join(' · ') || 'No details yet'}
              </div>
            </Link>
          ))}
          footer={
            <ListFooter
              page={page}
              pageSize={envelope?.pageSize ?? 25}
              total={envelope?.total ?? 0}
              totalPages={envelope?.totalPages ?? 1}
              onNavigate={(target) => void load(target)}
            />
          }
        />
      )}

      {adding && (
        <AddContactModal
          onClose={() => setAdding(false)}
          onCreated={() => {
            setAdding(false);
            setReloadKey((key) => key + 1);
          }}
        />
      )}
    </div>
  );
}

/** Add Contact modal: name required; the company picker comes from the API. */
function AddContactModal({ onClose, onCreated }: { onClose: () => void; onCreated: () => void }) {
  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [title, setTitle] = useState('');
  const [companyId, setCompanyId] = useState('');
  const [notes, setNotes] = useState('');
  const [companies, setCompanies] = useState<Company[]>([]);
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);

  useEffect(() => {
    let cancelled = false;
    fetchCompanies(1, 100)
      .then((envelope) => {
        if (!cancelled) {
          setCompanies(envelope.data);
        }
      })
      .catch(() => {
        // The picker degrades to a free-form list: creating the contact
        // without a company link still works.
      });

    return () => {
      cancelled = true;
    };
  }, []);

  const create = async () => {
    if (!name.trim()) {
      setError('Name is required.');
      return;
    }
    setPending(true);
    setError('');
    try {
      await createContact({ name: name.trim(), email, title, company_id: companyId, notes });
      onCreated();
    } catch {
      setError('The contact could not be saved — check your connection, then retry.');
      setPending(false);
    }
  };

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    void create();
  };

  return (
    <div className="fixed inset-0 z-30 flex items-center justify-center p-lg">
      <div aria-hidden="true" className="absolute inset-0 bg-light-primary/50" onClick={onClose} />
      <section
        role="dialog"
        aria-modal="true"
        aria-label="Add contact"
        className="relative z-10 w-full max-w-[420px] bg-light-surface text-light-on-surface border border-light-outline rounded shadow-[0_4px_12px_rgba(0,0,0,0.08)] max-h-[90vh] overflow-y-auto"
      >
        <header className="flex items-center justify-between px-lg py-md border-b border-light-outline">
          <h2 className="font-headline text-headline-md text-light-on-surface">Add Contact</h2>
          <button
            type="button"
            aria-label="Close dialog"
            onClick={onClose}
            className="inline-flex items-center justify-center w-[32px] h-[32px] rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
          >
            <Icon name="close" className="w-[18px] h-[18px]" />
          </button>
        </header>
        <form onSubmit={handleSubmit} noValidate>
          <div className="p-lg flex flex-col gap-md">
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Full name</span>
              <input
                type="text"
                required
                value={name}
                onChange={(event) => setName(event.target.value)}
                className={fieldClasses}
              />
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Email</span>
              <input
                type="email"
                value={email}
                onChange={(event) => setEmail(event.target.value)}
                className={fieldClasses}
              />
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Title</span>
              <input
                type="text"
                value={title}
                onChange={(event) => setTitle(event.target.value)}
                placeholder="VP Sales"
                className={fieldClasses}
              />
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Company</span>
              <select
                value={companyId}
                onChange={(event) => setCompanyId(event.target.value)}
                className={fieldClasses}
              >
                <option value="">No company</option>
                {companies.map((company) => (
                  <option key={company.id} value={company.id}>
                    {company.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Notes</span>
              <textarea
                value={notes}
                onChange={(event) => setNotes(event.target.value)}
                rows={3}
                className="w-full p-md rounded-sm bg-light-background text-light-on-surface border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change"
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
                className="h-[36px] px-md rounded-sm border border-light-outline font-label text-label-md text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
              >
                Cancel
              </button>
              <button
                type="submit"
                disabled={pending}
                className="h-[36px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-md hover:opacity-90 disabled:opacity-60 transition-opacity duration-state-change"
              >
                {pending ? 'Saving…' : 'Save contact'}
              </button>
            </div>
          </div>
        </form>
      </section>
    </div>
  );
}
