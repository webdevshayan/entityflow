import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
  daysSince,
  formatMoney,
  globalSearch,
  isOverdue,
  fetchDealsBoard,
  formatMoney as money,
} from '@/lib/crm';

/**
 * lib/crm.ts contract tests: envelope derivation, board normalization (the
 * closed stage list renders even when the API omits a column), money and
 * stall-timer formatting, and the global-search client's tolerant shape.
 */

const jwt = 'test-jwt';

beforeEach(() => {
  sessionStorage.setItem('ef_jwt', jwt);
});

afterEach(() => {
  sessionStorage.clear();
  vi.restoreAllMocks();
});

describe('formatMoney', () => {
  it('renders integer cents as currency', () => {
    expect(formatMoney(120000)).toBe('$1,200.00');
    expect(formatMoney(0)).toBe('$0.00');
  });

  it('renders a dash for missing or malformed values', () => {
    expect(formatMoney(undefined)).toBe('—');
    expect(money(Number.NaN)).toBe('—');
  });
});

describe('daysSince', () => {
  it('counts whole days from an ISO timestamp', () => {
    const now = new Date('2026-12-09T12:00:00Z');
    expect(daysSince('2026-12-02T12:00:00Z', now)).toBe(7);
    expect(daysSince('2026-12-09T06:00:00Z', now)).toBe(0);
  });

  it('clamps future timestamps and malformed input to 0', () => {
    const now = new Date('2026-12-09T12:00:00Z');
    expect(daysSince('2026-12-15T12:00:00Z', now)).toBe(0);
    expect(daysSince('not-a-date', now)).toBe(0);
    expect(daysSince(null, now)).toBe(0);
  });
});

describe('isOverdue', () => {
  it('flags open tasks with past due dates only', () => {
    const now = new Date('2026-12-09T12:00:00Z');
    const open = { status: 'open', due_at: '2026-12-01T00:00:00Z' };
    const future = { status: 'open', due_at: '2026-12-20T00:00:00Z' };
    const done = { status: 'done', due_at: '2026-12-01T00:00:00Z' };
    const undated = { status: 'open', due_at: null };

    expect(isOverdue(open, now)).toBe(true);
    expect(isOverdue(future, now)).toBe(false);
    expect(isOverdue(done, now)).toBe(false);
    expect(isOverdue(undated, now)).toBe(false);
  });
});

describe('fetchDealsBoard', () => {
  it('normalizes the API board to the closed stage list', async () => {
    const deal = {
      id: 'd-1',
      title: 'Renewal',
      stage: 'qualified',
      value_cents: 1,
      currency: 'USD',
      stage_entered_at: '2026-12-08T00:00:00Z',
    };
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({ board: { qualified: [deal] }, total: 1 }),
    });
    vi.stubGlobal('fetch', fetchMock);

    const board = await fetchDealsBoard();
    expect(board.total).toBe(1);
    expect(board.board.qualified).toHaveLength(1);
    // The API omitted every other column; the client still renders them.
    for (const stage of ['new', 'proposal', 'negotiation', 'won', 'lost']) {
      expect(board.board[stage]).toEqual([]);
    }
    expect(fetchMock.mock.calls[0][0]).toBe('/api/deals/board');
    expect(fetchMock.mock.calls[0][1].headers.Authorization).toBe(`Bearer ${jwt}`);
  });

  it('throws CrmApiError with the status on failure', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 500 }));
    await expect(fetchDealsBoard()).rejects.toMatchObject({ name: 'CrmApiError', status: 500 });
  });
});

describe('globalSearch', () => {
  it('tolerates missing groups and reports the meta total', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        results: { companies: [{ id: 'c-1', name: 'Globex' }] },
        meta: { query: 'globex', total: 1 },
      }),
    });
    vi.stubGlobal('fetch', fetchMock);

    const out = await globalSearch('globex');
    expect(out.total).toBe(1);
    expect(out.results.companies).toHaveLength(1);
    expect(out.results.leads).toEqual([]);
    expect(fetchMock.mock.calls[0][0]).toBe('/api/search?q=globex');
  });
});
