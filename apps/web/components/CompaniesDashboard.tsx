'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState, type FormEvent } from 'react';

import { createCompany, deleteCompany, listCompanies, type Company } from '@/lib/crm';

import { fieldClass, Modal, primaryButtonClass } from '@/components/Modal';
import { Icon } from '@/components/icons';

/**
 * Companies workspace: the tenant's CRM accounts as a responsive table that
 * collapses to stacked cards under 640px (each cell self-labeled via
 * data-label), an Add company dialog, and links through to the per-company
 * detail surface. Backed by GET/POST/DELETE /api/companies.
 */
export function CompaniesDashboard({ filter = '' }: { filter?: string }) {
  const [companies, setCompanies] = useState<Company[]>([]);
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      const envelope = await listCompanies();
      setCompanies(envelope.data);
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
      await deleteCompany(id);
      setCompanies((prev) => prev.filter((company) => company.id !== id));
    } catch {
      setError('Could not delete the company — please retry.');
    }
  };

  if (status === 'loading') {
    return <LoadingSkeleton />;
  }
  if (status === 'error') {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-error" />
        <p className="font-body text-body-md text-light-on-surface">
          Something went wrong loading companies. Please retry.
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
    ? companies.filter((company) =>
        `${company.name} ${company.domain ?? ''} ${company.industry ?? ''} ${company.notes ?? ''}`
          .toLowerCase()
          .includes(query),
      )
    : companies;

  return (
    <div className="flex flex-col gap-md">
      <div className="flex items-center justify-between gap-md">
        <p className="font-body text-body-sm text-light-on-surface-variant">
          {visible.length} compan{visible.length === 1 ? 'y' : 'ies'}
        </p>
        <button type="button" onClick={() => setAdding(true)} className={primaryButtonClass}>
          <Icon name="add" className="w-[18px] h-[18px]" />
          Add company
        </button>
      </div>
      {error && (
        <p role="alert" className="font-body text-body-sm text-error">
          {error}
        </p>
      )}

      {visible.length === 0 ? (
        <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
          <Icon name="folder" className="w-[32px] h-[32px] text-light-on-surface-variant" />
          <p className="font-body text-body-md text-light-on-surface">
            No companies yet. Add your first account to organize contacts and deals.
          </p>
        </div>
      ) : (
        <div className="w-full bg-light-surface border border-light-outline rounded overflow-hidden">
          <div className="overflow-x-auto ef-scroll-x">
            <table className="ef-table-cards w-full border-collapse text-left">
              <caption className="sr-only">Companies for your tenant</caption>
              <thead>
                <tr className="border-b border-light-outline bg-light-background">
                  {['Name', 'Domain', 'Industry', 'Notes'].map((header) => (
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
                {visible.map((company) => (
                  <tr
                    key={company.id}
                    className="hover:bg-light-surface-container transition-colors duration-state-change"
                  >
                    <td
                      data-label="Name"
                      className="px-md py-md font-label text-label-lg text-light-on-surface"
                    >
                      <Link
                        href={`/companies/${company.id}`}
                        className="hover:underline underline-offset-2"
                      >
                        {company.name}
                      </Link>
                    </td>
                    <td
                      data-label="Domain"
                      className="px-md py-md font-body text-body-md text-light-on-surface-variant"
                    >
                      {company.domain || '—'}
                    </td>
                    <td
                      data-label="Industry"
                      className="px-md py-md font-body text-body-md text-light-on-surface"
                    >
                      {company.industry || '—'}
                    </td>
                    <td
                      data-label="Notes"
                      className="px-md py-md font-body text-body-md text-light-on-surface-variant"
                    >
                      <span className="flex items-center justify-between gap-md">
                        <span className="truncate max-w-[16rem]">{company.notes || '—'}</span>
                        <button
                          type="button"
                          aria-label={`Delete ${company.name}`}
                          onClick={() => void remove(company.id)}
                          className="shrink-0 text-light-on-surface-variant hover:text-error transition-colors duration-state-change"
                        >
                          <Icon name="close" className="w-[16px] h-[16px]" />
                        </button>
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {adding && (
        <AddCompanyModal
          onClose={() => setAdding(false)}
          onCreated={(company) => {
            setAdding(false);
            setCompanies((prev) => [company, ...prev]);
          }}
        />
      )}
    </div>
  );
}

function AddCompanyModal({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (company: Company) => void;
}) {
  const [name, setName] = useState('');
  const [domain, setDomain] = useState('');
  const [industry, setIndustry] = useState('');
  const [notes, setNotes] = useState('');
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
      const created = await createCompany({
        name: name.trim(),
        domain: domain.trim() || undefined,
        industry: industry.trim() || undefined,
        notes: notes || undefined,
      });
      onCreated(created);
    } catch {
      setError('Could not create the company — please retry.');
      setPending(false);
    }
  };

  return (
    <Modal title="Add company" onClose={onClose}>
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
          <span className="font-label text-label-md text-light-on-surface">Domain (optional)</span>
          <input
            type="text"
            value={domain}
            onChange={(event) => setDomain(event.target.value)}
            placeholder="acme.com"
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">
            Industry (optional)
          </span>
          <input
            type="text"
            value={industry}
            onChange={(event) => setIndustry(event.target.value)}
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Notes (optional)</span>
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
            {pending ? 'Creating…' : 'Create company'}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function LoadingSkeleton() {
  return (
    <div className="flex flex-col gap-md" role="status" aria-live="polite">
      <span className="sr-only">Loading companies</span>
      <div className="h-6 w-1/3 bg-light-surface-container rounded-sm animate-pulse" aria-hidden />
      <div className="h-6 w-2/3 bg-light-surface-container rounded-sm animate-pulse" aria-hidden />
      <div className="h-6 w-1/2 bg-light-surface-container rounded-sm animate-pulse" aria-hidden />
    </div>
  );
}
