import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import ResolutionPage from '@/app/leads/resolve/page';

const pushMock = vi.fn();

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: pushMock, back: vi.fn() }),
}));

/**
 * Issue #42 — the duplicate-resolution surface follows the
 * `entityflow_duplicate_resolution` Stitch design and closes the UI gap from
 * issue #39: the review view is mounted and wired to the suggestions API
 * merged in #41:
 *   GET  /api/resolve/suggestions                 -> {suggestions: [...]}
 *   POST /api/resolve/suggestions/{id}/merge      -> {status: "merged"}
 *   POST /api/resolve/suggestions/{id}/dismiss    -> {status: "dismissed"}
 * Each suggestion's lead rows are enriched with GET /api/leads/{id} so the
 * split view can compare the real record fields.
 */

interface Suggestion {
  id: string;
  name: string;
  confidence: number;
  leads: Array<{ id: string; name: string }>;
}

interface Lead {
  id: string;
  name: string;
  company: string;
  email: string;
}

const sugA: Suggestion = {
  id: 'sug_1',
  name: 'Acme Corp',
  confidence: 0.87,
  leads: [
    { id: 'lead_1', name: 'John Smith' },
    { id: 'lead_2', name: 'J. Smith' },
  ],
};

const sugB: Suggestion = {
  id: 'sug_2',
  name: 'Globex',
  confidence: 0.64,
  leads: [
    { id: 'lead_3', name: 'Jane Roe' },
    { id: 'lead_4', name: 'J. Roe' },
  ],
};

const leadJohn: Lead = {
  id: 'lead_1',
  name: 'John Smith',
  company: 'Acme Corp',
  email: 'john@acme.com',
};
const leadJ: Lead = {
  id: 'lead_2',
  name: 'J. Smith',
  company: 'Acme Corporation',
  email: 'j.smith@acme.com',
};

function jsonOk(body: unknown) {
  return { ok: true, status: 200, json: async () => body };
}

function installFetch(handler: (url: string, init: RequestInit) => Promise<unknown>) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) =>
    handler(String(input), init ?? {}),
  );
  vi.stubGlobal('fetch', fetchMock);

  return fetchMock;
}

function standardFetch(suggestions: Suggestion[]) {
  return installFetch(async (url) => {
    if (url === '/api/resolve/suggestions') {
      return jsonOk({ suggestions });
    }
    const leadMatch = url.match(/^\/api\/leads\/(lead_\d+)$/);
    if (leadMatch) {
      const leads: Record<string, Lead> = {
        lead_1: leadJohn,
        lead_2: leadJ,
      };
      return jsonOk(leads[leadMatch[1]] ?? { id: leadMatch[1], name: '', company: '', email: '' });
    }
    throw new Error(`unexpected fetch: ${url}`);
  });
}

describe('duplicate resolution page (issue #42, closes the #39 UI gap)', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    sessionStorage.clear();
    sessionStorage.setItem('ef_jwt', 'test-jwt');
    pushMock.mockClear();
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('renders the split view: original record vs AI suggested match with confidence and counter', async () => {
    fetchMock = standardFetch([sugA, sugB]);

    render(<ResolutionPage />);

    expect(screen.getByRole('heading', { name: /duplicate resolution/i })).toBeTruthy();
    expect(await screen.findByText(/1 of 2 pending/i)).toBeTruthy();
    // Record values also appear in the conflicting-fields comparison rows,
    // so assert on the multiplicity instead of uniqueness.
    expect(screen.getAllByText('John Smith').length).toBeGreaterThan(0);
    expect((await screen.findAllByText('Acme Corp')).length).toBeGreaterThan(0);
    expect((await screen.findAllByText('john@acme.com')).length).toBeGreaterThan(0);
    expect(screen.getAllByText('J. Smith').length).toBeGreaterThan(0);
    expect((await screen.findAllByText('Acme Corporation')).length).toBeGreaterThan(0);
    expect((await screen.findAllByText('j.smith@acme.com')).length).toBeGreaterThan(0);
    expect(screen.getByText('87% Match')).toBeTruthy();
    expect(screen.getByRole('button', { name: /merge records/i })).toBeTruthy();
    expect(screen.getByRole('button', { name: /^ignore$/i })).toBeTruthy();
    expect(screen.getByRole('link', { name: /leads/i }).getAttribute('href')).toBe('/leads');
  });

  it('conflicting fields: differing fields render a read-only comparison, identical fields are skipped', async () => {
    fetchMock = standardFetch([sugA]);

    render(<ResolutionPage />);
    await screen.findByText('87% Match');

    // Name (John Smith vs J. Smith), Company and Email all differ -> 3 rows.
    // The comparison table renders only after BOTH /api/leads/{id} fetches
    // resolve, which can land a tick after the confidence badge (flaked on
    // CI's node 20), so await the table instead of asserting synchronously.
    expect(await screen.findByText(/conflicting fields/i)).toBeTruthy();
    expect(screen.getByText('Full Name')).toBeTruthy();
    expect(screen.getByText('Company Name')).toBeTruthy();
    expect(screen.getByText('Email')).toBeTruthy();
    // Both contested values appear (split view + comparison rows), so assert
    // on multiplicity.
    expect((await screen.findAllByText('J. Smith')).length).toBeGreaterThan(1);
    expect((await screen.findAllByText('j.smith@acme.com')).length).toBeGreaterThan(1);

    // Read-only: the #41 merge API takes no field selection (the first
    // record becomes canonical), so no radios may be rendered.
    expect(screen.queryByRole('radio')).toBeNull();
    expect(
      screen.getByText(/read-only . the first record becomes canonical on merge/i),
    ).toBeTruthy();
  });

  it('Merge Records retires the suggestion and advances to the next pending conflict', async () => {
    fetchMock = standardFetch([sugA, sugB]);
    fetchMock.mockImplementation(async (url: string, init: RequestInit) => {
      if (url === '/api/resolve/suggestions') {
        return jsonOk({ suggestions: [sugA, sugB] });
      }
      if (url === '/api/resolve/suggestions/sug_1/merge' && init.method === 'POST') {
        return jsonOk({ status: 'merged' });
      }
      const leadMatch = url.match(/^\/api\/leads\/(lead_\d+)$/);
      if (leadMatch) {
        const leads: Record<string, Lead> = { lead_1: leadJohn, lead_2: leadJ };
        return jsonOk(
          leads[leadMatch[1]] ?? { id: leadMatch[1], name: '', company: '', email: '' },
        );
      }
      throw new Error(`unexpected fetch: ${url}`);
    });

    render(<ResolutionPage />);
    await screen.findByText('87% Match');

    fireEvent.click(screen.getByRole('button', { name: /merge records/i }));

    await waitFor(() => expect(screen.getByText(/2 of 2 pending/i)).toBeTruthy());
    const mergeCall = fetchMock.mock.calls.find(
      ([callUrl]) => String(callUrl) === '/api/resolve/suggestions/sug_1/merge',
    );
    expect(mergeCall).toBeDefined();
    const headers = ((mergeCall as unknown as [string, RequestInit])[1].headers ?? {}) as Record<
      string,
      string
    >;
    expect(headers['Authorization']).toBe('Bearer test-jwt');
  });

  it('Ignore dismisses the suggestion without touching the leads', async () => {
    fetchMock = standardFetch([sugA]);
    fetchMock.mockImplementation(async (url: string, init: RequestInit) => {
      if (url === '/api/resolve/suggestions') {
        return jsonOk({ suggestions: [sugA] });
      }
      if (url === '/api/resolve/suggestions/sug_1/dismiss' && init.method === 'POST') {
        return jsonOk({ status: 'dismissed' });
      }
      const leadMatch = url.match(/^\/api\/leads\/(lead_\d+)$/);
      if (leadMatch) {
        const leads: Record<string, Lead> = { lead_1: leadJohn, lead_2: leadJ };
        return jsonOk(
          leads[leadMatch[1]] ?? { id: leadMatch[1], name: '', company: '', email: '' },
        );
      }
      throw new Error(`unexpected fetch: ${url}`);
    });

    render(<ResolutionPage />);
    await screen.findByText('87% Match');

    fireEvent.click(screen.getByRole('button', { name: /^ignore$/i }));

    await waitFor(() => expect(screen.getByText(/no pending duplicates/i)).toBeTruthy());
    const dismissCall = fetchMock.mock.calls.find(
      ([callUrl]) => String(callUrl) === '/api/resolve/suggestions/sug_1/dismiss',
    );
    expect(dismissCall).toBeDefined();
  });

  it('empty state: with no pending duplicates the page says so instead of rendering the split view', async () => {
    fetchMock = standardFetch([]);

    render(<ResolutionPage />);

    expect(await screen.findByText(/no pending duplicates/i)).toBeTruthy();
    expect(screen.queryByRole('button', { name: /merge records/i })).toBeNull();
    expect(screen.getByRole('link', { name: /back to leads/i }).getAttribute('href')).toBe(
      '/leads',
    );
  });

  it('responsive contract: comparison cards and conflict rows shrink below min-content and long tokens wrap', async () => {
    // Measured failure on the real page (rendered production build, real
    // Chromium, long real-shaped records): /leads/resolve scrolled the page
    // 152px horizontally at 360px and 266px at 1024px. Cause: the split-view
    // articles and the conflict-row columns are grid children, so their
    // default min-width: auto floors each track at the longest unbreakable
    // token (an email address). jsdom cannot evaluate layout, so the class
    // pair IS the contract, same as the ResponsiveSheets contracts.
    fetchMock = standardFetch([sugA]);

    render(<ResolutionPage />);
    await screen.findByText('87% Match');
    await screen.findByText(/conflicting fields/i);

    // Split view: both cards must be shrinkable grid children...
    const section = screen.getByLabelText(/record comparison/i);
    const cards = section.querySelectorAll('article');
    expect(cards.length).toBe(2);
    for (const card of cards) {
      expect(card.className).toContain('min-w-0');
      // ...and their text block must wrap long tokens (overflow-wrap
      // inherits to the name, company and email elements inside).
      const textBlock = card.querySelector('div.flex.flex-col.gap-sm');
      expect(textBlock).not.toBeNull();
      expect(textBlock?.className).toContain('break-words');
    }

    // Conflicting fields: every row's columns must shrink and wrap too.
    const conflicts = screen.getByLabelText(/conflicting fields/i);
    const rows = conflicts.querySelectorAll('div.divide-y > div');
    expect(rows.length).toBeGreaterThan(0);
    for (const row of rows) {
      const cols = row.querySelectorAll(':scope > div');
      expect(cols.length).toBe(3);
      for (const col of cols) {
        expect(col.className).toContain('min-w-0');
        expect(col.className).toContain('break-words');
      }
    }
  });
});
