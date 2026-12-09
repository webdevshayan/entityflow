'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState, type FormEvent } from 'react';

import { createCompany, fetchCompanies, type Company, type Envelope } from '@/lib/crm';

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
 * Companies view: the CRM account directory. One ResponsiveList renders the
 * table (>=640px) and the card stack (<640px) from the same envelope, the
 * Add Company modal posts through lib/crm, and every row links to the
 * company detail page.
 */
export function CompaniesView() {
  const [status, setStatus] = useState<Status>('loading');
  const [envelope, setEnvelope] = useState<Envelope<Company> | null>(null);
  const [page, setPage] = useState(1);
  const [adding, setAdding] = useState(false);
  const [reloadKey, setReloadKey] = useState(0);

  const load = useCallback(async (target: number) => {
    setStatus('loading');
    try {
      const result = await fetchCompanies(target);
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
          {rows.length > 0 ? `${envelope?.total ?? 0} companies` : ''}
        </p>
        <button
          type="button"
          onClick={() => setAdding(true)}
          className="inline-flex items-center justify-center gap-sm h-[36px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-md hover:opacity-90 transition-opacity duration-state-change"
        >
          <Icon name="add" className="w-[16px] h-[16px]" />
          Add Company
        </button>
      </div>

      {status === 'loading' && <CrmLoading label="companies" />}
      {status === 'empty' && (
        <CrmEmpty
          message="No companies yet."
          hint="Add the first account to hang contacts and deals off it."
        />
      )}
      {status === 'error' && (
        <CrmError
          message="Companies could not load — check your connection, then retry."
          onRetry={() => void load(page)}
        />
      )}
      {status === 'ready' && (
        <ResponsiveList
          headers={['Name', 'Domain', 'Industry', 'Size', 'Notes']}
          table={
            <tbody className="divide-y divide-light-outline">
              {rows.map((company) => (
                <tr
                  key={company.id}
                  className="hover:bg-light-surface-container transition-colors duration-state-change"
                >
                  <td className="px-md py-md font-label text-label-lg text-light-on-surface">
                    <Link
                      href={`/companies/${company.id}`}
                      className="hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-light-primary rounded-sm"
                    >
                      {company.name}
                    </Link>
                  </td>
                  <td className={cellMuted}>{company.domain || '—'}</td>
                  <td className={cellBase}>{company.industry || '—'}</td>
                  <td className={cellMuted}>{company.size || '—'}</td>
                  <td className={cellMuted}>{company.notes || '—'}</td>
                </tr>
              ))}
            </tbody>
          }
          cards={rows.map((company) => (
            <Link
              key={company.id}
              href={`/companies/${company.id}`}
              className="block px-md py-md hover:bg-light-surface-container transition-colors duration-state-change"
            >
              <div className="flex items-center justify-between">
                <span className="font-label text-label-lg text-light-on-surface">
                  {company.name}
                </span>
                <Icon
                  name="arrow_upward"
                  className="w-[16px] h-[16px] text-light-on-surface-variant rotate-45"
                />
              </div>
              <div className="font-body text-body-sm text-light-on-surface-variant mt-xs">
                {[company.domain, company.industry, company.size].filter(Boolean).join(' · ') ||
                  'No profile yet'}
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
        <AddCompanyModal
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

/** Add Company modal: name is the only required field, mirroring the API. */
function AddCompanyModal({ onClose, onCreated }: { onClose: () => void; onCreated: () => void }) {
  const [name, setName] = useState('');
  const [domain, setDomain] = useState('');
  const [industry, setIndustry] = useState('');
  const [size, setSize] = useState('');
  const [notes, setNotes] = useState('');
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);

  const create = async () => {
    if (!name.trim()) {
      setError('Name is required.');
      return;
    }
    setPending(true);
    setError('');
    try {
      await createCompany({ name: name.trim(), domain, industry, size, notes });
      onCreated();
    } catch {
      setError('The company could not be saved — check your connection, then retry.');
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
        aria-label="Add company"
        className="relative z-10 w-full max-w-[420px] bg-light-surface text-light-on-surface border border-light-outline rounded shadow-[0_4px_12px_rgba(0,0,0,0.08)] max-h-[90vh] overflow-y-auto"
      >
        <header className="flex items-center justify-between px-lg py-md border-b border-light-outline">
          <h2 className="font-headline text-headline-md text-light-on-surface">Add Company</h2>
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
              <span className="font-label text-label-md text-light-on-surface">Name</span>
              <input
                type="text"
                required
                value={name}
                onChange={(event) => setName(event.target.value)}
                className={fieldClasses}
              />
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Domain</span>
              <input
                type="text"
                value={domain}
                onChange={(event) => setDomain(event.target.value)}
                placeholder="globex.com"
                className={fieldClasses}
              />
            </label>
            <div className="grid grid-cols-2 gap-md">
              <label className="flex flex-col gap-sm w-full">
                <span className="font-label text-label-md text-light-on-surface">Industry</span>
                <input
                  type="text"
                  value={industry}
                  onChange={(event) => setIndustry(event.target.value)}
                  className={fieldClasses}
                />
              </label>
              <label className="flex flex-col gap-sm w-full">
                <span className="font-label text-label-md text-light-on-surface">Size</span>
                <input
                  type="text"
                  value={size}
                  onChange={(event) => setSize(event.target.value)}
                  placeholder="250"
                  className={fieldClasses}
                />
              </label>
            </div>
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
                {pending ? 'Saving…' : 'Save company'}
              </button>
            </div>
          </div>
        </form>
      </section>
    </div>
  );
}
