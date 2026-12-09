import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { AddLeadModal } from '@/components/AddLeadModal';
import SettingsPage from '@/app/settings/page';

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn(), refresh: vi.fn() }),
}));

afterEach(() => {
  cleanup();
});

/**
 * Responsive deep-audit contracts for the overlay surfaces (issue #62):
 * below 640px every dialog docks to the bottom edge as a full-bleed sheet
 * (items-end + rounded-t), from 640px up it centers as a bounded dialog
 * (sm:items-center + sm:rounded). Class contracts are pinned here because
 * jsdom does not evaluate media queries — the class pair IS the contract.
 */
describe('overlay sheets — issue #62 mobile sheet contract', () => {
  it('AddLeadModal docks to the bottom edge on mobile and centers from 640px', () => {
    render(<AddLeadModal onClose={() => {}} />);

    const dialog = screen.getByRole('dialog', { name: /add lead/i });
    const overlay = dialog.parentElement;
    expect(overlay?.className).toContain('items-end');
    expect(overlay?.className).toContain('sm:items-center');
    expect(dialog.className).toContain('rounded-t');
    expect(dialog.className).toContain('sm:rounded');
    expect(dialog.className).toContain('max-h-[85vh]');
    expect(dialog.className).toContain('overflow-y-auto');
  });

  it('Settings dialog docks to the bottom edge on mobile and centers from 640px', () => {
    render(<SettingsPage />);

    const dialog = screen.getByRole('dialog', { name: /llm api key settings/i });
    expect(dialog.className).toContain('rounded-t');
    expect(dialog.className).toContain('sm:rounded');
    expect(dialog.className).toContain('max-h-[85vh]');
    expect(dialog.className).toContain('overflow-y-auto');
    const overlay = dialog.closest('.min-h-screen');
    expect(overlay?.className).toContain('items-end');
    expect(overlay?.className).toContain('sm:items-center');
  });
});
