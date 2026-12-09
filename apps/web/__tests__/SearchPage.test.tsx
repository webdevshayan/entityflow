import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import SearchPage from '@/app/search/page';

const pushMock = vi.fn();

let searchParams = 'q=acme';

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: pushMock, back: vi.fn() }),
  usePathname: () => '/search',
  useSearchParams: () => new URLSearchParams(searchParams),
}));

/**
 * Global search (GET /api/search?q=): one query spans leads, companies,
 * contacts, deals, and tasks; each group links straight to the owning
 * surface, and the query rides the URL so back/forward and sharing work.
 */

const searchResults = {
  results: {
    leads: [{ id: 'ld_1', name: 'Acme lead', subtitle: 'Acme Systems', href: '/leads/ld_1' }],
    companies: [
      { id: 'co_1', name: 'Acme Systems', subtitle: 'acme.com', href: '/companies/co_1' },
    ],
    contacts: [
      { id: 'ct_1', name: 'Ada Lovelace', subtitle: 'ada@acme.com', href: '/contacts/ct_1' },
    ],
    deals: [
      { id: 'dl_1', name: 'Platform renewal', subtitle: 'proposal', href: '/deals?deal=dl_1' },
    ],
    tasks: [{ id: 'tk_1', name: 'Intro call', subtitle: 'call', href: '/tasks' }],
    total: 5,
  },
  meta: { q: 'acme', total: 5 },
};

function okResponse(body: unknown) {
  return { ok: true, status: 200, json: async () => body };
}

describe('global search results page', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    sessionStorage.clear();
    sessionStorage.setItem('ef_jwt', 'test-jwt');
    pushMock.mockClear();
    searchParams = 'q=acme';
    fetchMock = vi.fn(() => Promise.resolve(okResponse(searchResults)));
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('queries /api/search with the q parameter and renders grouped, linked hits', async () => {
    render(<SearchPage />);

    expect(await screen.findByText(/5 results for “acme”/i)).toBeTruthy();

    const searchCall = fetchMock.mock.calls.find(([url]) =>
      String(url).startsWith('/api/search?q='),
    );
    expect(searchCall).toBeDefined();
    expect(String(searchCall?.[0])).toBe('/api/search?q=acme');

    expect(screen.getByRole('region', { name: /leads results/i })).toBeTruthy();
    expect(screen.getByRole('region', { name: /companies results/i })).toBeTruthy();
    expect(screen.getByRole('region', { name: /deals results/i })).toBeTruthy();
    expect(screen.queryByRole('region', { name: /tasks results/i })).toBeTruthy();

    const leadLink = screen.getByRole('link', { name: /acme lead/i });
    expect(leadLink.getAttribute('href')).toBe('/leads/ld_1');
    const dealLink = screen.getByRole('link', { name: /platform renewal/i });
    expect(dealLink.getAttribute('href')).toBe('/deals?deal=dl_1');
  });

  it('an empty query shows the prompt instead of hitting the API', async () => {
    searchParams = '';
    render(<SearchPage />);

    expect(await screen.findByText(/type a query/i)).toBeTruthy();
    expect(fetchMock.mock.calls.some(([url]) => String(url).startsWith('/api/search'))).toBe(false);
  });

  it('a no-hit query renders the empty state', async () => {
    fetchMock.mockResolvedValue(
      okResponse({
        results: { leads: [], companies: [], contacts: [], deals: [], tasks: [], total: 0 },
        meta: { q: 'zzz', total: 0 },
      }),
    );
    searchParams = 'q=zzz';
    render(<SearchPage />);

    expect(await screen.findByText(/no matches for “zzz”/i)).toBeTruthy();
  });
});
