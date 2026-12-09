import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { DealsBoard } from '@/components/DealsBoard';
import { DEAL_STAGES, STAGE_LABELS, type Deal } from '@/lib/crm';
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

vi.mock('@/lib/crm', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/crm')>();
  return {
    ...actual,
    listDeals: vi.fn(),
    listCompanies: vi.fn(),
    moveDealStage: vi.fn(),
  };
});

import { listCompanies, listDeals } from '@/lib/crm';

/**
 * Responsive deep-audit contracts for the deals surface (issue #62):
 * the board renders every stage column in order, the ?deal= deep link
 * focuses exactly one card (aria-current + ring target), and terminal
 * deals expose no stage-move controls. The stacked-card layout itself is
 * CSS-owned (.ef-kanban in globals.css: column below 640px, shared row
 * above) and is pinned by the markup contracts tested here.
 */

const mockListDeals = vi.mocked(listDeals);
const mockListCompanies = vi.mocked(listCompanies);

function deal(overrides: Partial<Deal>): Deal {
  return {
    id: 'dl_1',
    name: 'Platform renewal',
    stage: 'proposal',
    value_cents: 2500000,
    close_date: '2026-12-31',
    company_id: 'co_1',
    ...overrides,
  } as Deal;
}

describe('DealsBoard — issue #62 responsive deep-audit contracts', () => {
  it('renders one column per stage in pipeline order', async () => {
    mockListDeals.mockResolvedValue({ data: [deal({})], meta: {} } as never);
    mockListCompanies.mockResolvedValue({ data: [{ id: 'co_1', name: 'Acme' }] } as never);

    render(<DealsBoard />);

    await screen.findByText('Platform renewal');
    for (const stage of DEAL_STAGES) {
      expect(screen.getByRole('listitem', { name: `${STAGE_LABELS[stage]} stage` })).toBeTruthy();
    }
  });

  it('focuses exactly the ?deal= card via aria-current', async () => {
    mockListDeals.mockResolvedValue({
      data: [deal({ id: 'dl_1', name: 'Alpha' }), deal({ id: 'dl_2', name: 'Beta' })],
      meta: {},
    } as never);
    mockListCompanies.mockResolvedValue({ data: [] } as never);

    render(<DealsBoard focusDealId="dl_2" />);

    const focused = await screen.findByText('Beta');
    const card = focused.closest('article');
    expect(card?.getAttribute('aria-current')).toBe('true');
    expect(card?.id).toBe('deal-dl_2');
    expect(screen.getByText('Alpha').closest('article')?.getAttribute('aria-current')).toBeNull();
  });

  it('terminal deals carry no stage-move controls (no dead buttons)', async () => {
    mockListDeals.mockResolvedValue({
      data: [deal({ id: 'dl_w', stage: 'won', name: 'Closed won' })],
      meta: {},
    } as never);
    mockListCompanies.mockResolvedValue({ data: [] } as never);

    render(<DealsBoard />);

    await screen.findByText('Closed won');
    expect(screen.queryByRole('button', { name: /move Closed won/i })).toBeNull();
  });
});
