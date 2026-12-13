import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { Modal } from '@/components/Modal';

/**
 * The shared modal shell (deep-audit, issue #62): the mobile shape is a
 * full-bleed bottom sheet, the desktop shape is the centered rounded dialog,
 * and Escape, the backdrop tap, and the Tab focus trap behave identically in
 * both.
 */
describe('Modal shell', () => {
  afterEach(() => cleanup());

  function setUp() {
    const onClose = vi.fn();
    render(
      <Modal title="New deal" onClose={onClose}>
        <button type="button">First field action</button>
        <button type="button">Last field action</button>
      </Modal>,
    );
    return { onClose };
  }

  it('renders the full-bleed sheet contract on mobile and the dialog above sm', () => {
    setUp();

    const dialog = screen.getByRole('dialog', { name: 'New deal' });
    const overlay = dialog.parentElement as HTMLElement;

    // Mobile sheet: no overlay padding, top corners only, square sides.
    expect(overlay.getAttribute('class')).toContain('p-0');
    expect(dialog.getAttribute('class')).toContain('rounded-t');
    expect(dialog.getAttribute('class')).toContain('rounded-b-none');

    // Desktop dialog: overlay padding returns and all corners are rounded.
    expect(overlay.getAttribute('class')).toContain('sm:p-xl');
    expect(dialog.getAttribute('class')).toContain('sm:rounded');
  });

  it('closes on Escape', () => {
    const { onClose } = setUp();
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('closes on a backdrop tap but not on clicks inside the dialog', () => {
    const { onClose } = setUp();

    const dialog = screen.getByRole('dialog', { name: 'New deal' });
    const overlay = dialog.parentElement as HTMLElement;

    fireEvent.click(overlay);
    expect(onClose).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: 'First field action' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('wraps Tab at the focusable edges', () => {
    setUp();

    const close = screen.getByRole('button', { name: 'Close New deal' });
    const last = screen.getByRole('button', { name: 'Last field action' });

    // Initial focus lands inside the dialog, not behind the overlay.
    expect(document.activeElement).toBe(close);

    last.focus();
    fireEvent.keyDown(document, { key: 'Tab' });
    expect(document.activeElement).toBe(close);

    fireEvent.keyDown(document, { key: 'Tab', shiftKey: true });
    expect(document.activeElement).toBe(last);
  });
});
