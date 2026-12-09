import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { LeadsDashboard } from '@/components/LeadsDashboard';

const pushMock = vi.fn();

vi.mock('next/navigation', () => ({
  usePathname: () => '/leads',
  useRouter: () => ({ push: pushMock, refresh: vi.fn() }),
}));

/**
 * Test-first contract for issue #5 — Web Leads Dashboard, pinned to the
 * wire format the Go API actually serves (apps/api/leads):
 *   GET /api/leads?page=<n>&limit=<n>
 *   -> 200 { data: Lead[], meta: { page, limit, total } }
 * The client derives totalPages = ceil(total / limit); the pagination tests
 * below exercise that derivation end to end through real-shaped responses.
 * The tenant JWT is read from sessionStorage key `ef_jwt` and sent as
 * `Authorization: Bearer <jwt>` on every leads fetch.
 *
 * Issue #42 redesign additions: the design's "Showing X-Y of Z" pagination
 * label replaces "Page X of Y", rows are selectable and a "Resolve duplicates"
 * action POSTs the selected ids to POST /api/resolve (issue #8) and routes to
 * the resolution review surface (issue #39/#42).
 */

interface Lead {
  id: string;
  name: string;
  company: string;
  email: string;
  status?: string;
}

/** Raw wire envelope the API returns — meta is nested and there is no totalPages. */
interface LeadsApiEnvelope {
  data: Lead[];
  meta: { page: number; limit: number; total: number };
}

const ada: Lead = {
  id: 'lead_1',
  name: 'Ada Lovelace',
  company: 'Analytical Engines Ltd',
  email: 'ada@analytical.dev',
  status: 'new',
};

const grace: Lead = {
  id: 'lead_2',
  name: 'Grace Hopper',
  company: 'Navy Systems Inc',
  email: 'grace@navy.mil',
  status: 'qualified',
};

// Builds a raw API-shaped response. The page shows `leads.length` rows and
// `totalPages` pages exist at the requested limit, so total covers all prior
// full pages plus this one — consistent with what a real API would answer.
function apiEnvelope(leads: Lead[], page = 1, totalPages = 1, limit = 10): LeadsApiEnvelope {
  const total = Math.max(0, (totalPages - 1) * limit) + leads.length;

  return { data: leads, meta: { page, limit, total } };
}

function okResponse(body: unknown) {
  return { ok: true, status: 200, json: async () => body };
}

describe('LeadsDashboard', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    sessionStorage.clear();
    pushMock.mockClear();
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('renders a leads table with (name, company, email, status) populated from GET /api/leads', async () => {
    sessionStorage.setItem('ef_jwt', 'test-jwt-123');
    fetchMock.mockResolvedValue(okResponse(apiEnvelope([ada, grace])));

    render(<LeadsDashboard />);

    const table = await screen.findByRole('table');
    expect(table).toBeTruthy();
    for (const header of ['Name', 'Company', 'Email', 'Status']) {
      expect(screen.getByRole('columnheader', { name: header })).toBeTruthy();
    }
    expect(screen.getByText('Ada Lovelace')).toBeTruthy();
    expect(screen.getByText('Analytical Engines Ltd')).toBeTruthy();
    expect(screen.getByText('ada@analytical.dev')).toBeTruthy();
    expect(screen.getByText('Grace Hopper')).toBeTruthy();
    expect(screen.getByText('grace@navy.mil')).toBeTruthy();
  });

  it('renders the row status as a pill when the lead carries one', async () => {
    fetchMock.mockResolvedValue(okResponse(apiEnvelope([ada])));

    render(<LeadsDashboard />);

    const pill = await screen.findByText('new');
    expect(pill.className).toContain('rounded-full');
  });

  it('selectable rows: select-all checks every row and drives the Resolve duplicates action', async () => {
    fetchMock.mockResolvedValueOnce(okResponse(apiEnvelope([ada, grace])));
    fetchMock.mockResolvedValueOnce(okResponse({ entities: [] }));

    render(<LeadsDashboard />);
    await screen.findByText('Ada Lovelace');

    // No resolve action before a selection exists.
    expect(screen.queryByRole('button', { name: /resolve duplicates/i })).toBeNull();

    fireEvent.click(screen.getByLabelText('Select all leads'));

    const adaBox = screen.getByLabelText('Select Ada Lovelace') as HTMLInputElement;
    const graceBox = screen.getByLabelText('Select Grace Hopper') as HTMLInputElement;
    expect(adaBox.checked).toBe(true);
    expect(graceBox.checked).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: /resolve duplicates/i }));

    await waitFor(() => expect(pushMock).toHaveBeenCalledWith('/leads/resolve'));
    const resolveCall = fetchMock.mock.calls.find(([url]) => String(url) === '/api/resolve');
    expect(resolveCall).toBeDefined();
    const [, init] = resolveCall as unknown as [string, RequestInit];
    expect(init.method).toBe('POST');
    expect(JSON.parse(String(init.body))).toEqual({ lead_ids: ['lead_1', 'lead_2'] });
  });

  it('changing the filter clears a stale selection so hidden rows are never submitted', async () => {
    fetchMock.mockResolvedValue(okResponse(apiEnvelope([ada, grace])));

    const view = render(<LeadsDashboard filter="" />);
    await screen.findByText('Ada Lovelace');

    fireEvent.click(screen.getByLabelText('Select Ada Lovelace'));
    fireEvent.click(screen.getByLabelText('Select Grace Hopper'));
    expect(screen.getByText(/2 selected/i)).toBeTruthy();

    // The parent filters client-side; the previous selection must not
    // survive rows the user can no longer see.
    view.rerender(<LeadsDashboard filter="grace" />);

    expect(screen.queryByText(/\d+ selected/i)).toBeNull();
    expect(screen.queryByRole('button', { name: /resolve duplicates/i })).toBeNull();
    expect((screen.getByLabelText('Select Grace Hopper') as HTMLInputElement).checked).toBe(false);
  });

  it('search filter: rows whose fields do not match the query are hidden client-side', async () => {
    fetchMock.mockResolvedValue(okResponse(apiEnvelope([ada, grace])));

    render(<LeadsDashboard filter="grace" />);
    await screen.findByText('Grace Hopper');

    expect(screen.queryByText('Ada Lovelace')).toBeNull();
    expect(screen.getByText('Grace Hopper')).toBeTruthy();
  });

  it('pagination: clicking next requests page=2 and the indicator reflects the change; prev returns to page=1', async () => {
    fetchMock.mockResolvedValueOnce(okResponse(apiEnvelope([ada], 1, 2, 10)));
    fetchMock.mockResolvedValueOnce(okResponse(apiEnvelope([grace], 2, 2, 10)));
    fetchMock.mockResolvedValueOnce(okResponse(apiEnvelope([ada], 1, 2, 10)));

    render(<LeadsDashboard />);
    await screen.findByText('Ada Lovelace');

    fireEvent.click(screen.getByRole('button', { name: /next page/i }));
    await screen.findByText('Grace Hopper');

    const nextCall = fetchMock.mock.calls.at(-1) as unknown[] | undefined;
    expect(nextCall).toBeDefined();
    expect(String(nextCall?.[0])).toContain('page=2');
    expect(String(nextCall?.[0])).toContain('limit=10');
    expect(screen.getByText(/showing 11-11 of 11/i)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /previous page/i }));
    await screen.findByText('Ada Lovelace');

    const prevCall = fetchMock.mock.calls.at(-1) as unknown[] | undefined;
    expect(String(prevCall?.[0])).toContain('page=1');
    expect(screen.getByText(/showing 1-10 of 11/i)).toBeTruthy();
  });

  it('empty state: zero leads renders the empty-state message and an Add leads CTA, not a blank table', async () => {
    fetchMock.mockResolvedValue(okResponse(apiEnvelope([], 1, 0)));

    render(<LeadsDashboard />);

    expect(await screen.findByText(/no leads yet/i)).toBeTruthy();
    expect(screen.getByRole('button', { name: /add leads/i })).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('loading state: a skeleton with a status announcement renders while the request is pending', async () => {
    fetchMock.mockReturnValue(new Promise(() => {}));

    render(<LeadsDashboard />);

    expect(screen.getByRole('status')).toBeTruthy();
    expect(screen.getByText(/loading leads/i)).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('error state: a rejected fetch renders an error message and Retry re-fetches the current page', async () => {
    fetchMock.mockRejectedValueOnce(new Error('network down'));

    render(<LeadsDashboard />);

    expect(await screen.findByText(/something went wrong/i)).toBeTruthy();
    expect(screen.getByRole('button', { name: /retry/i })).toBeTruthy();

    fetchMock.mockResolvedValueOnce(okResponse(apiEnvelope([ada])));
    fireEvent.click(screen.getByRole('button', { name: /retry/i }));

    expect(await screen.findByRole('table')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('tenant scoping: the fetch carries the tenant JWT from sessionStorage as a Bearer header', async () => {
    sessionStorage.setItem('ef_jwt', 'test-jwt-123');
    fetchMock.mockResolvedValue(okResponse(apiEnvelope([], 1, 0)));

    render(<LeadsDashboard />);
    await screen.findByText(/no leads yet/i);

    expect(fetchMock).toHaveBeenCalled();
    const [url, init] = fetchMock.mock.calls[0] as unknown[] as [
      unknown,
      { headers?: unknown } | undefined,
    ];
    expect(String(url)).toContain('/api/leads');
    const headers = (init?.headers ?? {}) as Record<string, string>;
    expect(headers['Authorization']).toBe('Bearer test-jwt-123');
  });
});
