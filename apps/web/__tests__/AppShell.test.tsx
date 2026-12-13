import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { AppShell } from '@/components/AppShell';

const { usePathnameMock } = vi.hoisted(() => ({
  usePathnameMock: vi.fn(() => '/leads'),
}));

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn(), back: vi.fn() }),
  usePathname: usePathnameMock,
}));

/**
 * The app shell chrome: the mobile drawer contract from the responsive
 * deep-audit (issue #62) — the hamburger opens the sidebar below md, and the
 * drawer closes on navigation, on Escape, and on the backdrop tap, with the
 * Escape path independent of the account menu state.
 */
describe('AppShell mobile drawer', () => {
  afterEach(() => {
    cleanup();
    usePathnameMock.mockReset();
    usePathnameMock.mockReturnValue('/leads');
  });

  it('opens the drawer from the hamburger and closes it on Escape', () => {
    render(
      <AppShell>
        <main>content</main>
      </AppShell>,
    );

    const trigger = screen.getByRole('button', { name: 'Open navigation menu' });
    expect(trigger.getAttribute('aria-expanded')).toBe('false');

    fireEvent.click(trigger);
    expect(trigger.getAttribute('aria-expanded')).toBe('true');

    const sidebar = screen.getByLabelText('Sidebar');
    expect(sidebar.getAttribute('class')).toContain('translate-x-0');

    // Escape closes the drawer even when the account menu has never opened.
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(trigger.getAttribute('aria-expanded')).toBe('false');
    expect(sidebar.getAttribute('class')).toContain('-translate-x-full');
  });

  it('closes the drawer from the backdrop tap', () => {
    render(
      <AppShell>
        <main>content</main>
      </AppShell>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Open navigation menu' }));
    expect(screen.getByLabelText('Sidebar').getAttribute('class')).toContain('translate-x-0');

    const backdrop = screen
      .getAllByRole('button', { name: 'Close navigation menu' })
      .find((button) => button.className.includes('bg-black/30'));
    expect(backdrop).toBeDefined();
    fireEvent.click(backdrop as HTMLElement);
    expect(screen.getByLabelText('Sidebar').getAttribute('class')).toContain('-translate-x-full');
  });

  it('closes the drawer on client-side navigation', () => {
    const { rerender } = render(
      <AppShell>
        <main>first</main>
      </AppShell>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Open navigation menu' }));
    expect(screen.getByLabelText('Sidebar').getAttribute('class')).toContain('translate-x-0');

    // A pathname change re-renders the same shell instance with a new route.
    usePathnameMock.mockReturnValueOnce('/tasks');
    rerender(
      <AppShell>
        <main>second</main>
      </AppShell>,
    );
    expect(screen.getByLabelText('Sidebar').getAttribute('class')).toContain('-translate-x-full');
  });
});
