import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { LeadsDashboard } from '@/components/LeadsDashboard';

/**
 * Test-first contract for issue #5 — Web Leads Dashboard.
 * These tests pin the public behaviour of the dashboard and the
 * GET /api/leads envelope before any implementation exists:
 *   GET /api/leads?page=<n>&pageSize=<n>
 *   -> 200 { data: Lead[], page, pageSize, total, totalPages }
 * The tenant JWT is read from sessionStorage key `ef_jwt` and sent as
 * `Authorization: Bearer <jwt>` on every leads fetch.
 */

interface Lead {
  id: string;
  name: string;
  company: string;
  email: string;
  status: string;
}

interface LeadsEnvelope {
  data: Lead[];
  page: number;
  pageSize: number;
  total: number;
  totalPages: number;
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

function envelope(leads: Lead[], page = 1, totalPages = 1, pageSize = 10): LeadsEnvelope {
  return { data: leads, page, pageSize, total: leads.length * totalPages, totalPages };
}

function okResponse(body: LeadsEnvelope) {
  return { ok: true, status: 200, json: async () => body };
}

describe('LeadsDashboard', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    sessionStorage.clear();
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('renders a leads table with (name, company, email, status) populated from GET /api/leads', async () => {
    sessionStorage.setItem('ef_jwt', 'test-jwt-123');
    fetchMock.mockResolvedValue(okResponse(envelope([ada, grace])));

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

  it('pagination: clicking next requests page=2 and the indicator reflects the change; prev returns to page=1', async () => {
    fetchMock.mockResolvedValueOnce(okResponse(envelope([ada], 1, 2, 1)));
    fetchMock.mockResolvedValueOnce(okResponse(envelope([grace], 2, 2, 1)));
    fetchMock.mockResolvedValueOnce(okResponse(envelope([ada], 1, 2, 1)));

    render(<LeadsDashboard />);
    await screen.findByText('Ada Lovelace');

    fireEvent.click(screen.getByRole('button', { name: /next page/i }));
    await screen.findByText('Grace Hopper');

    const nextCall = fetchMock.mock.calls.at(-1) as unknown[] | undefined;
    expect(nextCall).toBeDefined();
    expect(String(nextCall?.[0])).toContain('page=2');
    expect(screen.getByText(/page 2 of 2/i)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /previous page/i }));
    await screen.findByText('Ada Lovelace');

    const prevCall = fetchMock.mock.calls.at(-1) as unknown[] | undefined;
    expect(String(prevCall?.[0])).toContain('page=1');
    expect(screen.getByText(/page 1 of 2/i)).toBeTruthy();
  });

  it('empty state: zero leads renders the empty-state message and an Add leads CTA, not a blank table', async () => {
    fetchMock.mockResolvedValue(okResponse(envelope([], 1, 0)));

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

    fetchMock.mockResolvedValueOnce(okResponse(envelope([ada])));
    fireEvent.click(screen.getByRole('button', { name: /retry/i }));

    expect(await screen.findByRole('table')).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('tenant scoping: the fetch carries the tenant JWT from sessionStorage as a Bearer header', async () => {
    sessionStorage.setItem('ef_jwt', 'test-jwt-123');
    fetchMock.mockResolvedValue(okResponse(envelope([], 1, 0)));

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
