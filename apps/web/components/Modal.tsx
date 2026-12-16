'use client';

import { useEffect, useRef, type ReactNode } from 'react';

import { Icon } from '@/components/icons';

/**
 * Shared modal shell for the CRM surfaces: the standard dialog chrome the
 * AddLeadModal introduced — overlay, focus trap (initial focus on the first
 * focusable, Tab wraps at the edges), Escape closes, backdrop click closes —
 * generalized so every record form stacks vertically inside it on mobile.
 *
 * Responsive contract (deep-audit, issue #62): below sm the dialog is a
 * full-bleed bottom sheet — it spans the viewport edge to edge with square
 * side edges, top corners only, and no overlay padding; from sm up it is the
 * centered, rounded dialog. The focus trap and Escape/backdrop closing are
 * identical in both shapes.
 */
export function Modal({
  title,
  onClose,
  children,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const dialogRef = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    // Move initial focus into the dialog so keyboard users do not start
    // behind the overlay.
    const focusables = dialogRef.current?.querySelectorAll<HTMLElement>(
      'a[href], button:not([disabled]), input:not([disabled]), select, textarea',
    );
    focusables?.[0]?.focus();

    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        onClose();
        return;
      }
      if (event.key !== 'Tab') {
        return;
      }
      // Minimal focus trap: wrap Tab at the dialog's focusable edges.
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

    document.addEventListener('keydown', onKey);

    return () => document.removeEventListener('keydown', onKey);
  }, [onClose]);

  return (
    <div
      className="fixed inset-0 z-30 flex items-end sm:items-center justify-center bg-black/30 p-0 sm:p-xl"
      onClick={(event) => {
        // Backdrop tap closes; clicks on the dialog itself never reach this
        // branch because React stops at the currentTarget comparison.
        if (event.target === event.currentTarget) {
          onClose();
        }
      }}
    >
      <dialog
        ref={dialogRef}
        aria-modal="true"
        aria-label={title}
        open
        className="relative w-full max-w-md bg-light-surface border-t border-light-outline rounded-t rounded-b-none sm:rounded sm:border-x sm:border-b p-lg flex flex-col gap-md shadow-[0_8px_24px_rgba(0,0,0,0.12)] max-h-[85vh] overflow-y-auto"
      >
        <header className="flex items-center justify-between gap-md">
          <h2 className="font-headline text-headline-md text-light-on-surface">{title}</h2>
          <button
            type="button"
            aria-label={`Close ${title}`}
            onClick={onClose}
            className="inline-flex items-center justify-center w-8 h-8 rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
          >
            <Icon name="close" className="w-[18px] h-[18px]" />
          </button>
        </header>
        {children}
      </dialog>
    </div>
  );
}

/** Shared input/select styling for the CRM forms (stacks vertically). */
export const fieldClass =
  'h-[40px] w-full px-md rounded-sm bg-light-surface text-light-on-surface placeholder:text-light-on-surface-variant border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change';

/** Shared primary button styling. */
export const primaryButtonClass =
  'inline-flex items-center justify-center gap-sm h-[40px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-lg hover:opacity-90 disabled:opacity-60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-light-primary focus-visible:ring-offset-2 transition-opacity duration-state-change';

/** Shared secondary button styling. */
export const secondaryButtonClass =
  'inline-flex items-center justify-center gap-sm h-[40px] px-md rounded-sm border border-light-outline bg-light-surface text-light-on-surface font-label text-label-md hover:bg-light-surface-container transition-colors duration-state-change';
