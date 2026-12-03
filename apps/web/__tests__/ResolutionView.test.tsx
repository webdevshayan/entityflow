import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import ResolutionView from '../components/ResolutionView';
import { BYOK_STORAGE_KEY } from '../lib/byok';

/**
 * Test-first contract for issue #10 — Web Entity Resolution View.
 * The view reads suggested duplicate groups from GET /api/resolve/suggestions,
 * renders confidence badges, and merges/dismisses only via explicit buttons.
 * Every AI-related call carries the BYOK header from #9's sessionStorage
 * store. All network traffic is mocked — no real requests.
 */

const TEST_KEY = 'sk-test-key-9';

const SUGGESTIONS = [
  {
    id: 'sug-1',
    name: 'Acme Corp',
    confidence: 0.92,
    leads: [
      { id: 'lead-1', name: 'Acme Corp' },
      { id: 'lead-2', name: 'Acme Corp.' },
    ],
  },
  {
    id: 'sug-2',
    name: 'Initech',
    confidence: 0.43,
    leads: [
      { id: 'lead-3', name: 'Initech LLC' },
      { id: 'lead-4', name: 'Initech' },
    ],
  },
];

type MockResponse = { ok: boolean; status: number; json: () => Promise<unknown> };
type FetchHandler = (url: string, init: RequestInit) => Promise<MockResponse>;

function jsonResponse(body: unknown): MockResponse {
  return { ok: true, status: 200, json: async () => body };
}

function installFetch(handler: FetchHandler) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) =>
    handler(String(input), (init ?? {}) as RequestInit),
  );
  vi.stubGlobal('fetch', fetchMock);

  return fetchMock;
}

function suggestionsHandler(): FetchHandler {
  return async (url) => {
    if (url === '/api/resolve/suggestions') {
      return jsonResponse({ suggestions: SUGGESTIONS });
    }
    throw new Error(`unexpected fetch: ${url}`);
  };
}

function calledWith(fetchMock: ReturnType<typeof vi.fn>, needle: string): [string, RequestInit] {
  const call = fetchMock.mock.calls.find((c) => String(c[0]).includes(needle));
  if (!call) {
    throw new Error(`no fetch call matching ${needle}`);
  }

  return call as [string, RequestInit];
}

beforeEach(() => {
  sessionStorage.clear();
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('ResolutionView (issue #10)', () => {
  it('renders suggested duplicate groups with their member leads from the suggestions endpoint', async () => {
    const fetchMock = installFetch(suggestionsHandler());

    render(<ResolutionView />);

    await screen.findByRole('listitem', { name: /suggestion: acme corp/i });
    expect(fetchMock).toHaveBeenCalledWith('/api/resolve/suggestions', expect.anything());
    expect(screen.getByText('Acme Corp.')).toBeTruthy();
    expect(screen.getByText('Initech LLC')).toBeTruthy();
  });

  it('renders confidence badges with the exact mocked percentages', async () => {
    installFetch(suggestionsHandler());

    render(<ResolutionView />);

    await screen.findByRole('listitem', { name: /suggestion: acme corp/i });
    expect(screen.getByText('92%')).toBeTruthy();
    expect(screen.getByText('43%')).toBeTruthy();
  });

  it('Merge calls the merge endpoint with the group id and removes the group on 200', async () => {
    const fetchMock = installFetch(async (url) => {
      if (url === '/api/resolve/suggestions') {
        return jsonResponse({ suggestions: SUGGESTIONS });
      }
      if (url === '/api/resolve/suggestions/sug-1/merge') {
        return jsonResponse({ merged: true });
      }
      throw new Error(`unexpected fetch: ${url}`);
    });

    render(<ResolutionView />);
    const card = await screen.findByRole('listitem', { name: /suggestion: acme corp/i });
    fireEvent.click(within(card).getByRole('button', { name: /merge/i }));

    await waitFor(() =>
      expect(screen.queryByRole('listitem', { name: /suggestion: acme corp/i })).toBeNull(),
    );

    const [url, init] = calledWith(fetchMock, '/merge');
    expect(url).toBe('/api/resolve/suggestions/sug-1/merge');
    expect(init.method).toBe('POST');
    expect(screen.queryByText('Acme Corp.')).toBeNull();
    expect(screen.getByRole('listitem', { name: /suggestion: initech/i })).toBeTruthy();
  });

  it('Dismiss removes the suggestion and reports the status update to the API', async () => {
    const fetchMock = installFetch(async (url) => {
      if (url === '/api/resolve/suggestions') {
        return jsonResponse({ suggestions: SUGGESTIONS });
      }
      if (url === '/api/resolve/suggestions/sug-2/dismiss') {
        return jsonResponse({ dismissed: true });
      }
      throw new Error(`unexpected fetch: ${url}`);
    });

    render(<ResolutionView />);
    const card = await screen.findByRole('listitem', { name: /suggestion: initech/i });
    fireEvent.click(within(card).getByRole('button', { name: /dismiss/i }));

    await waitFor(() =>
      expect(screen.queryByRole('listitem', { name: /suggestion: initech/i })).toBeNull(),
    );

    const [url, init] = calledWith(fetchMock, '/dismiss');
    expect(url).toBe('/api/resolve/suggestions/sug-2/dismiss');
    expect(init.method).toBe('POST');
    expect(screen.queryByText('Initech LLC')).toBeNull();
  });

  it('low-confidence groups carry a warning marker; confident ones do not', async () => {
    installFetch(suggestionsHandler());

    render(<ResolutionView />);
    const confident = await screen.findByRole('listitem', { name: /suggestion: acme corp/i });
    const low = screen.getByRole('listitem', { name: /suggestion: initech/i });

    const lowBadge = within(low).getByText('43%');
    const highBadge = within(confident).getByText('92%');
    expect(lowBadge.className).toContain('warning');
    expect(lowBadge.getAttribute('aria-label')).toMatch(/low confidence/i);
    expect(highBadge.className).not.toContain('warning');
    expect(highBadge.getAttribute('aria-label')).toMatch(/confidence/i);
  });

  it('AI calls carry the BYOK header from the #9 store on suggestions and status updates', async () => {
    sessionStorage.setItem(BYOK_STORAGE_KEY, TEST_KEY);
    const fetchMock = installFetch(async (url) => {
      if (url === '/api/resolve/suggestions') {
        return jsonResponse({ suggestions: SUGGESTIONS });
      }
      if (url === '/api/resolve/suggestions/sug-2/dismiss') {
        return jsonResponse({ dismissed: true });
      }
      throw new Error(`unexpected fetch: ${url}`);
    });

    render(<ResolutionView />);
    await screen.findByRole('listitem', { name: /suggestion: acme corp/i });

    const [, suggestionsInit] = calledWith(fetchMock, '/api/resolve/suggestions');
    expect((suggestionsInit.headers as Record<string, string>)['X-LLM-API-Key']).toBe(TEST_KEY);

    fireEvent.click(
      within(screen.getByRole('listitem', { name: /suggestion: initech/i })).getByRole('button', {
        name: /dismiss/i,
      }),
    );
    await waitFor(() =>
      expect(screen.queryByRole('listitem', { name: /suggestion: initech/i })).toBeNull(),
    );

    const [, dismissInit] = calledWith(fetchMock, '/dismiss');
    expect((dismissInit.headers as Record<string, string>)['X-LLM-API-Key']).toBe(TEST_KEY);
  });
});

describe('ResolutionView — merge/dismiss failures surface an alert (PR #29 review fix)', () => {
  function failingActionHandler(
    action: 'merge' | 'dismiss',
    shouldFail: () => boolean,
  ): FetchHandler {
    return async (url) => {
      if (url === '/api/resolve/suggestions') {
        return jsonResponse({ suggestions: SUGGESTIONS });
      }
      if (url.includes(`/${action}`)) {
        if (shouldFail()) {
          return { ok: false, status: 502, json: async () => ({ error: 'provider_unavailable' }) };
        }

        return jsonResponse({ [action]: true });
      }
      throw new Error(`unexpected fetch: ${url}`);
    };
  }

  it('keeps the group visible and shows an alert when merging fails', async () => {
    installFetch(failingActionHandler('merge', () => true));

    render(<ResolutionView />);
    const group = await screen.findByRole('listitem', { name: /suggestion: acme corp/i });

    fireEvent.click(within(group).getByRole('button', { name: /merge/i }));

    await waitFor(() => expect(screen.getByRole('alert')).toBeTruthy());
    // The group is NOT removed on failure — success is never implied.
    expect(screen.getByRole('listitem', { name: /suggestion: acme corp/i })).toBeTruthy();
  });

  it('keeps the group visible and shows an alert when dismissing fails', async () => {
    installFetch(failingActionHandler('dismiss', () => true));

    render(<ResolutionView />);
    const group = await screen.findByRole('listitem', { name: /suggestion: initech/i });

    fireEvent.click(within(group).getByRole('button', { name: /dismiss/i }));

    await waitFor(() => expect(screen.getByRole('alert')).toBeTruthy());
    expect(screen.getByRole('listitem', { name: /suggestion: initech/i })).toBeTruthy();
  });

  it('removes the group and clears the alert once a failed merge is retried successfully', async () => {
    let fail = true;
    installFetch(failingActionHandler('merge', () => fail));

    render(<ResolutionView />);
    const group = await screen.findByRole('listitem', { name: /suggestion: acme corp/i });
    fireEvent.click(within(group).getByRole('button', { name: /merge/i }));
    await waitFor(() => expect(screen.getByRole('alert')).toBeTruthy());

    fail = false;
    fireEvent.click(within(group).getByRole('button', { name: /merge/i }));

    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(screen.queryByRole('listitem', { name: /suggestion: acme corp/i })).toBeNull();
  });

  it('encodes the suggestion id in merge and dismiss URLs', async () => {
    const WEIRD_ID = 'sug/1 id';
    const weird = [
      { id: WEIRD_ID, name: 'Globex', confidence: 0.8, leads: [{ id: 'lead-9', name: 'Globex' }] },
    ];
    const fetchMock = installFetch(async (url) => {
      if (url === '/api/resolve/suggestions') {
        return jsonResponse({ suggestions: weird });
      }
      if (url.includes('/merge') || url.includes('/dismiss')) {
        return jsonResponse({ ok: true });
      }
      throw new Error(`unexpected fetch: ${url}`);
    });

    render(<ResolutionView />);
    const group = await screen.findByRole('listitem', { name: /suggestion: globex/i });
    fireEvent.click(within(group).getByRole('button', { name: /merge/i }));
    await waitFor(() =>
      expect(screen.queryByRole('listitem', { name: /suggestion: globex/i })).toBeNull(),
    );

    expect(
      String(fetchMock.mock.calls.find((c) => String(c[0]).includes('/merge'))?.[0]),
    ).toContain(encodeURIComponent(WEIRD_ID));

    render(<ResolutionView />);
    const group2 = await screen.findByRole('listitem', { name: /suggestion: globex/i });
    fireEvent.click(within(group2).getByRole('button', { name: /dismiss/i }));
    await waitFor(() =>
      expect(screen.getAllByRole('listitem', { name: /suggestion: globex/i })).toHaveLength(1),
    );
    expect(
      String(fetchMock.mock.calls.find((c) => String(c[0]).includes('/dismiss'))?.[0]),
    ).toContain(encodeURIComponent(WEIRD_ID));
  });
});
