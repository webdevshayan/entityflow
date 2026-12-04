'use client';

import { useEffect, useState, type FormEvent } from 'react';

import { ApiError } from '@/lib/api';
import { tenantAuthHeaders } from '@/lib/leads';

const fieldClasses =
  'h-[40px] w-full px-md rounded-sm bg-light-surface text-light-on-surface placeholder:text-light-on-surface-variant border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change';

const networkError = 'Unable to add the lead — please try again.';

/**
 * The dashboard's "Add Lead" action (issue #42, top bar per the Stitch
 * design): a standard modal over the workspace that POSTs the new record to
 * POST /api/leads (issue #4 contract) and closes on success — the table
 * refreshes through the caller.
 */
export function AddLeadModal({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated?: () => void;
}) {
  const [name, setName] = useState('');
  const [company, setCompany] = useState('');
  const [email, setEmail] = useState('');
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);

    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  const createLead = async () => {
    if (!name.trim() || !email.trim()) {
      return;
    }

    setPending(true);
    setError('');
    try {
      const res = await fetch('/api/leads', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', ...tenantAuthHeaders() },
        body: JSON.stringify({ name: name.trim(), company: company.trim(), email: email.trim() }),
      });
      if (!res.ok) {
        const body: unknown = await res.json().catch(() => null);
        const detail =
          typeof body === 'object' && body !== null && 'error' in body
            ? String((body as { error: unknown }).error)
            : '';
        throw new ApiError(res.status, detail);
      }
      onCreated?.();
      onClose();
    } catch (err) {
      setError(
        err instanceof ApiError && err.status === 422
          ? 'Enter a valid name and email.'
          : networkError,
      );
      setPending(false);
    }
  };

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    void createLead();
  };

  return (
    <div className="fixed inset-0 z-30 flex items-center justify-center p-lg">
      <div aria-hidden="true" className="absolute inset-0 bg-light-primary/50" onClick={onClose} />
      <section
        role="dialog"
        aria-modal="true"
        aria-label="Add lead"
        className="relative z-10 w-full max-w-[400px] bg-light-surface text-light-on-surface border border-light-outline rounded shadow-[0_4px_12px_rgba(0,0,0,0.08)]"
      >
        <header className="flex items-center justify-between px-lg py-md border-b border-light-outline">
          <h2 className="font-headline text-headline-md text-light-on-surface">Add Lead</h2>
          <button
            type="button"
            aria-label="Close dialog"
            onClick={onClose}
            className="inline-flex items-center justify-center w-[32px] h-[32px] rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
          >
            <span className="material-symbols-outlined text-[18px]">close</span>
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
              <span className="font-label text-label-md text-light-on-surface">Company</span>
              <input
                type="text"
                value={company}
                onChange={(event) => setCompany(event.target.value)}
                className={fieldClasses}
              />
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Email</span>
              <input
                type="email"
                required
                value={email}
                onChange={(event) => setEmail(event.target.value)}
                className={fieldClasses}
              />
            </label>

            {error && (
              <p role="alert" className="font-body text-body-sm text-error">
                {error}
              </p>
            )}
          </div>

          <footer className="flex items-center justify-end gap-sm px-lg py-md border-t border-light-outline bg-light-background">
            <button
              type="button"
              onClick={onClose}
              className="inline-flex items-center justify-center h-[40px] px-md rounded-sm bg-transparent text-light-on-surface-variant font-label text-label-lg hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={pending}
              className="inline-flex items-center justify-center h-[40px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-lg hover:opacity-90 disabled:opacity-60 transition-opacity duration-state-change"
            >
              {pending ? 'Adding…' : 'Add Lead'}
            </button>
          </footer>
        </form>
      </section>
    </div>
  );
}
