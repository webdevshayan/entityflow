'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState, type FormEvent } from 'react';

import { createContact, deleteContact, listCompanies, listContacts, type Contact } from '@/lib/crm';

import { fieldClass, Modal, primaryButtonClass } from '@/components/Modal';
import { Icon } from '@/components/icons';

/**
 * Contacts workspace: the tenant's people as a responsive table that
 * collapses to stacked cards under 640px (cells self-labeled via
 * data-label), an Add contact dialog with an optional company link, and
 * per-row delete. Backed by GET/POST/DELETE /api/contacts.
 */
export function ContactsDashboard({ filter = '' }: { filter?: string }) {
  const [contacts, setContacts] = useState<Contact[]>([]);
  const [companyNames, setCompanyNames] = useState<Record<string, string>>({});
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      const [contactsEnvelope, companiesEnvelope] = await Promise.all([
        listContacts(),
        listCompanies(),
      ]);
      const names: Record<string, string> = {};
      for (const company of companiesEnvelope.data) {
        names[company.id] = company.name;
      }
      setCompanyNames(names);
      setContacts(contactsEnvelope.data);
      setStatus('ready');
    } catch {
      setStatus('error');
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const remove = async (id: string) => {
    setError('');
    try {
      await deleteContact(id);
      setContacts((prev) => prev.filter((contact) => contact.id !== id));
    } catch {
      setError('Could not delete the contact — please retry.');
    }
  };

  if (status === 'loading') {
    return (
      <div className="flex flex-col gap-md" role="status" aria-live="polite">
        <span className="sr-only">Loading contacts</span>
        <div
          className="h-6 w-1/3 bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
        <div
          className="h-6 w-2/3 bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
      </div>
    );
  }
  if (status === 'error') {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-error" />
        <p className="font-body text-body-md text-light-on-surface">
          Something went wrong loading contacts. Please retry.
        </p>
        <button type="button" onClick={() => void load()} className={primaryButtonClass}>
          <Icon name="refresh" className="w-[18px] h-[18px]" />
          Retry
        </button>
      </div>
    );
  }

  const query = filter.trim().toLowerCase();
  const visible = query
    ? contacts.filter((contact) =>
        `${contact.name} ${contact.email ?? ''} ${contact.phone ?? ''} ${contact.title ?? ''} ${
          companyNames[contact.company_id ?? ''] ?? ''
        }`
          .toLowerCase()
          .includes(query),
      )
    : contacts;

  return (
    <div className="flex flex-col gap-md">
      <div className="flex items-center justify-between gap-md">
        <p className="font-body text-body-sm text-light-on-surface-variant">
          {visible.length} contact{visible.length === 1 ? '' : 's'}
        </p>
        <button type="button" onClick={() => setAdding(true)} className={primaryButtonClass}>
          <Icon name="add" className="w-[18px] h-[18px]" />
          Add contact
        </button>
      </div>
      {error && (
        <p role="alert" className="font-body text-body-sm text-error">
          {error}
        </p>
      )}

      {visible.length === 0 ? (
        <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
          <Icon name="group" className="w-[32px] h-[32px] text-light-on-surface-variant" />
          <p className="font-body text-body-md text-light-on-surface">
            No contacts yet. Add the first person or promote one from your leads.
          </p>
        </div>
      ) : (
        <div className="w-full bg-light-surface border border-light-outline rounded overflow-hidden">
          <div className="overflow-x-auto ef-scroll-x">
            <table className="ef-table-cards w-full border-collapse text-left">
              <caption className="sr-only">Contacts for your tenant</caption>
              <thead>
                <tr className="border-b border-light-outline bg-light-background">
                  {['Name', 'Email', 'Phone', 'Title', 'Company'].map((header) => (
                    <th
                      key={header}
                      scope="col"
                      className="px-md py-sm font-label text-label-md text-light-on-surface-variant"
                    >
                      <span>{header}</span>
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-light-outline">
                {visible.map((contact) => (
                  <tr
                    key={contact.id}
                    className="hover:bg-light-surface-container transition-colors duration-state-change"
                  >
                    <td
                      data-label="Name"
                      className="px-md py-md font-label text-label-lg text-light-on-surface"
                    >
                      <span className="flex items-center justify-between gap-md">
                        <span className="truncate">{contact.name}</span>
                        <button
                          type="button"
                          aria-label={`Delete ${contact.name}`}
                          onClick={() => void remove(contact.id)}
                          className="shrink-0 text-light-on-surface-variant hover:text-error transition-colors duration-state-change"
                        >
                          <Icon name="close" className="w-[16px] h-[16px]" />
                        </button>
                      </span>
                    </td>
                    <td
                      data-label="Email"
                      className="px-md py-md font-body text-body-md text-light-on-surface-variant"
                    >
                      {contact.email || '—'}
                    </td>
                    <td
                      data-label="Phone"
                      className="px-md py-md font-body text-body-md text-light-on-surface"
                    >
                      {contact.phone || '—'}
                    </td>
                    <td
                      data-label="Title"
                      className="px-md py-md font-body text-body-md text-light-on-surface-variant"
                    >
                      {contact.title || '—'}
                    </td>
                    <td
                      data-label="Company"
                      className="px-md py-md font-body text-body-md text-light-on-surface"
                    >
                      {contact.company_id ? (
                        <Link
                          href={`/companies/${contact.company_id}`}
                          className="hover:underline underline-offset-2"
                        >
                          {companyNames[contact.company_id] ?? 'View company'}
                        </Link>
                      ) : (
                        '—'
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {adding && (
        <AddContactModal
          companies={Object.entries(companyNames).map(([id, name]) => ({ id, name }))}
          onClose={() => setAdding(false)}
          onCreated={(contact) => {
            setAdding(false);
            setContacts((prev) => [contact, ...prev]);
          }}
        />
      )}
    </div>
  );
}

function AddContactModal({
  companies,
  onClose,
  onCreated,
}: {
  companies: Array<{ id: string; name: string }>;
  onClose: () => void;
  onCreated: (contact: Contact) => void;
}) {
  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [phone, setPhone] = useState('');
  const [title, setTitle] = useState('');
  const [companyId, setCompanyId] = useState('');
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
      const created = await createContact({
        name: name.trim(),
        email: email.trim() || undefined,
        phone: phone.trim() || undefined,
        title: title.trim() || undefined,
        company_id: companyId || undefined,
      });
      onCreated(created);
    } catch {
      setError('Could not create the contact — please retry.');
      setPending(false);
    }
  };

  return (
    <Modal title="Add contact" onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-md">
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Full name</span>
          <input
            type="text"
            required
            value={name}
            onChange={(event) => setName(event.target.value)}
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Email (optional)</span>
          <input
            type="email"
            value={email}
            onChange={(event) => setEmail(event.target.value)}
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Phone (optional)</span>
          <input
            type="tel"
            value={phone}
            onChange={(event) => setPhone(event.target.value)}
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Title (optional)</span>
          <input
            type="text"
            value={title}
            onChange={(event) => setTitle(event.target.value)}
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Company (optional)</span>
          <select
            value={companyId}
            onChange={(event) => setCompanyId(event.target.value)}
            className={fieldClass}
          >
            <option value="">No company</option>
            {companies.map((company) => (
              <option key={company.id} value={company.id}>
                {company.name}
              </option>
            ))}
          </select>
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
            {pending ? 'Creating…' : 'Create contact'}
          </button>
        </div>
      </form>
    </Modal>
  );
}
