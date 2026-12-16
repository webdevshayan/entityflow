'use client';

import { useEffect, useRef, useState, type FormEvent } from 'react';

import { ApiError } from '@/lib/api';
import { tenantAuthHeaders } from '@/lib/leads';
import { Icon } from '@/components/icons';

const fieldClasses =
  'h-[40px] w-full px-md rounded-sm bg-light-surface text-light-on-surface placeholder:text-light-on-surface-variant border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change';

const networkError = 'Unable to add the lead — please try again.';

/**
 * The dashboard's "Add Lead" action (issue #42, top bar per the Stitch
 * design): a standard modal over the workspace that POSTs the new record to
 * POST /api/leads (issue #4 contract) and closes on success — the table
 * refreshes through the caller. Focus is trapped inside the dialog (initial
 * focus lands on the first field, Tab wraps) and Escape still closes.
 *
 * Responsive contract (issue #62 deep audit): below 640px the dialog docks
 * to the bottom edge as a full-bleed sheet — same pattern as the shared
 * Modal shell — and becomes a centered dialog from 640px up.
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
  const dialogRef = useRef<HTMLElement>(null);
  const firstFieldRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    // Move initial focus into the dialog so keyboard users do not start
    // behind the overlay.
    firstFieldRef.current?.focus();

    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        onClose();
        return;
      }
      if (event.key !== 'Tab') {
        return;
      }
      // Minimal focus trap: wrap Tab at the dialog's focusable edges.
      const focusables = dialogRef.current?.querySelectorAll<HTMLElement>(
        'a[href], button:not([disabled]), input:not([disabled]), select, textarea',
      );
      if (!focusables || focusables.length === 0) {
        return;
      }
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      const active = document.activeElement;
      if (event.shiftKey && (active === first || !dialogRef.current?.contains(active))) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && active === last) {
        event.preventDefault();
        first.focus();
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
    <div className="fixed inset-0 z-30 flex items-end sm:items-center justify-center sm:p-lg">
      <div aria-hidden="true" className="absolute inset-0 bg-light-primary/50" onClick={onClose} />
      <section
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-label="Add lead"
        className="relative z-10 w-full sm:max-w-[400px] max-h-[85vh] overflow-y-auto bg-light-surface text-light-on-surface border border-light-outline rounded-t sm:rounded shadow-[0_4px_12px_rgba(0,0,0,0.08)]"
      >
        <header className="flex items-center justify-between px-lg py-md border-b border-light-outline">
          <h2 className="font-headline text-headline-md text-light-on-surface">Add Lead</h2>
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
                ref={firstFieldRef}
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
