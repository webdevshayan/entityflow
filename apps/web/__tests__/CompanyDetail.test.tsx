import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { CompanyDetail } from '@/components/CompanyDetail';

const pushMock = vi.fn();

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: pushMock, back: vi.fn() }),
  usePathname: () => '/companies/co_1',
}));

/**
 * Company detail: the record with an inline edit (PATCH), the linked
 * contacts and deals, and the per-entity activity feed (GET /api/tasks
 * ?entity_type=company&entity_id=…). Foreign or unknown ids surface a
 * not-found state, never another tenant's data.
 */

const company = {
  id: 'co_1',
  name: 'Acme Systems',
  domain: 'acme.com',
  industry: 'Manufacturing',
  notes: 'Anchor account for the Q1 push.',
  created_at: '2026-01-01T00:00:00Z',
};

const contactsEnvelope = {
  data: [
    {
      id: 'ct_1',
      name: 'Ada Lovelace',
      email: 'ada@acme.com',
      title: 'CTO',
      company_id: 'co_1',
      created_at: '2026-01-01T00:00:00Z',
    },
  ],
  meta: { page: 1, limit: 50, total: 1 },
};

const dealsEnvelope = {
  data: [
    {
      id: 'dl_1',
      name: 'Platform renewal',
      company_id: 'co_1',
      value_cents: 5_000_000,
      stage: 'proposal',
      stage_entered_at: '2026-01-01T00:00:00Z',
      created_at: '2026-01-01T00:00:00Z',
    },
    {
      id: 'dl_other',
      name: 'Someone else',
      company_id: 'co_99',
      value_cents: 1,
      stage: 'discovery',
      stage_entered_at: '2026-01-01T00:00:00Z',
      created_at: '2026-01-01T00:00:00Z',
    },
  ],
  meta: { page: 1, limit: 100, total: 2 },
};

const tasksEnvelope = {
  data: [
    {
      id: 'tk_1',
      type: 'note',
      subject: 'Kickoff recap',
      status: 'done',
      entity_type: 'company',
      entity_id: 'co_1',
      created_at: '2026-12-01T00:00:00Z',
    },
  ],
  meta: { page: 1, limit: 100, total: 1 },
};

function jsonResponse(url: string, init?: RequestInit) {
  const urlText = String(url);
  if (urlText === '/api/companies/co_1') {
    if (init?.method === 'PATCH') {
      const body = JSON.parse(String(init.body)) as { name?: string };
      return {
        ok: true,
        status: 200,
        json: async () => ({ ...company, name: body.name ?? company.name }),
      };
    }

    return { ok: true, status: 200, json: async () => company };
  }
  if (urlText.startsWith('/api/contacts')) {
    return { ok: true, status: 200, json: async () => contactsEnvelope };
  }
  if (urlText.startsWith('/api/deals')) {
    return { ok: true, status: 200, json: async () => dealsEnvelope };
  }
  if (urlText.startsWith('/api/tasks')) {
    return { ok: true, status: 200, json: async () => tasksEnvelope };
  }

  return { ok: true, status: 200, json: async () => ({}) };
}

describe('company detail — record, links, activity feed', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    sessionStorage.clear();
    sessionStorage.setItem('ef_jwt', 'test-jwt');
    fetchMock = vi.fn((url: string, init?: RequestInit) =>
      Promise.resolve(jsonResponse(url, init)),
    );
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('renders the record, its linked contacts and deals, and fetches the company activity feed', async () => {
    render(<CompanyDetail id="co_1" />);

    expect(await screen.findByText('Acme Systems')).toBeTruthy();
    expect(screen.getByText('acme.com · Manufacturing')).toBeTruthy();
    expect(screen.getByText('Anchor account for the Q1 push.')).toBeTruthy();

    const contactLink = screen.getByRole('link', { name: /ada lovelace/i });
    expect(contactLink.getAttribute('href')).toBe('/contacts/ct_1');
    const dealLink = screen.getByRole('link', { name: /platform renewal/i });
    expect(dealLink.getAttribute('href')).toBe('/deals?deal=dl_1');
    // Another company's deal must not leak onto this page.
    expect(screen.queryByText('Someone else')).toBeNull();

    await waitFor(() => {
      const feedCall = fetchMock.mock.calls.find(([url]) => String(url).startsWith('/api/tasks?'));
      expect(feedCall).toBeDefined();
    });
    const feedUrl = String(
      fetchMock.mock.calls.find(([url]) => String(url).startsWith('/api/tasks?'))?.[0],
    );
    expect(feedUrl).toContain('entity_type=company');
    expect(feedUrl).toContain('entity_id=co_1');
    expect(screen.getByText('Kickoff recap')).toBeTruthy();
  });

  it('the edit dialog PATCHes only the editable fields', async () => {
    render(<CompanyDetail id="co_1" />);
    await screen.findByText('Acme Systems');

    fireEvent.click(screen.getByRole('button', { name: /edit/i }));
    const dialog = await screen.findByRole('dialog', { name: /edit company/i });

    fireEvent.change(within(dialog).getByLabelText('Company name'), {
      target: { value: 'Acme Systems Ltd' },
    });
    fireEvent.click(within(dialog).getByRole('button', { name: /save changes/i }));

    await waitFor(() => {
      const patchCall = fetchMock.mock.calls.find(
        ([url, init]) => String(url) === '/api/companies/co_1' && init?.method === 'PATCH',
      );
      expect(patchCall).toBeDefined();
    });
    const [, init] = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/api/companies/co_1' && init?.method === 'PATCH',
    ) as unknown as [string, RequestInit];
    const body = JSON.parse(String(init.body)) as Record<string, unknown>;
    expect(body.name).toBe('Acme Systems Ltd');
    expect(screen.getByText('Acme Systems Ltd')).toBeTruthy();
  });

  it('a foreign or deleted company renders the not-found state', async () => {
    fetchMock.mockImplementation((url: string) => {
      if (String(url) === '/api/companies/co_1') {
        return Promise.resolve({
          ok: false,
          status: 404,
          json: async () => ({ error: 'not_found' }),
        });
      }

      return Promise.resolve(jsonResponse(url));
    });

    render(<CompanyDetail id="co_1" />);

    expect(await screen.findByText(/does not exist or is not yours/i)).toBeTruthy();
  });
});
