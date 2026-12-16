import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AgentsPanel } from '@/components/AgentsPanel';

const pushMock = vi.fn();

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: pushMock, back: vi.fn() }),
  usePathname: () => '/agents',
}));

/**
 * The agents workspace (deterministic server-side rule engines — no LLM,
 * no keys): registry cards with triggers, the suggestion feed of the newest
 * outputs, and the persisted run log. The wire contract here is POST
 * /api/agent/run and GET /api/agent/runs.
 */

const companiesEnvelope = {
  data: [{ id: 'co_1', name: 'Acme Systems', created_at: '2026-01-01T00:00:00Z' }],
  meta: { page: 1, limit: 50, total: 1 },
};

const contactsEnvelope = {
  data: [{ id: 'ct_1', name: 'Ada Lovelace', created_at: '2026-01-01T00:00:00Z' }],
  meta: { page: 1, limit: 100, total: 1 },
};

const dealsEnvelope = {
  data: [
    {
      id: 'dl_1',
      name: 'Platform renewal',
      value_cents: 5_000_000,
      stage: 'proposal',
      stage_entered_at: '2026-01-01T00:00:00Z',
      created_at: '2026-01-01T00:00:00Z',
    },
  ],
  meta: { page: 1, limit: 100, total: 1 },
};

const leadsEnvelope = {
  data: [{ id: 'ld_1', name: 'Grace Hopper', company: 'Navy', email: 'grace@navy.mil' }],
  meta: { page: 1, limit: 100, total: 1 },
};

const runsEnvelope = {
  data: [],
  meta: { page: 1, limit: 25, total: 0 },
};

const leadScoreRun = {
  id: 'run_1',
  agent: 'lead-score',
  input_summary: 'scored 1 lead(s) from stored data',
  output: {
    scores: [
      {
        lead_id: 'ld_1',
        name: 'Grace Hopper',
        score: 82,
        tier: 'hot',
        reasons: ['touched in the last week'],
      },
    ],
    summary: { hot: 1, warm: 0, cold: 0, scored: 1 },
  },
  confidence: 0.6,
  created_at: '2026-12-09T10:00:00Z',
};

function jsonResponse(url: string) {
  if (String(url).startsWith('/api/agent/runs')) {
    return { ok: true, status: 200, json: async () => runsEnvelope };
  }
  if (String(url).startsWith('/api/companies')) {
    return { ok: true, status: 200, json: async () => companiesEnvelope };
  }
  if (String(url).startsWith('/api/contacts')) {
    return { ok: true, status: 200, json: async () => contactsEnvelope };
  }
  if (String(url).startsWith('/api/deals')) {
    return { ok: true, status: 200, json: async () => dealsEnvelope };
  }
  if (String(url).startsWith('/api/leads')) {
    return { ok: true, status: 200, json: async () => leadsEnvelope };
  }

  return { ok: true, status: 200, json: async () => ({}) };
}

describe('agents panel — registry, triggers, run log', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    sessionStorage.clear();
    sessionStorage.setItem('ef_jwt', 'test-jwt');
    fetchMock = vi.fn((url: string) => Promise.resolve(jsonResponse(url)));
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('renders all four registered agent cards with their run controls', async () => {
    render(<AgentsPanel />);

    await waitFor(() => {
      expect(screen.getByRole('button', { name: /run lead score/i })).toBeTruthy();
    });
    expect(screen.getByRole('button', { name: /run next best action/i })).toBeTruthy();
    expect(screen.getByRole('button', { name: /run deal risk/i })).toBeTruthy();
    expect(screen.getByRole('button', { name: /run auto task/i })).toBeTruthy();
    expect(screen.getByRole('heading', { name: /suggestion feed/i })).toBeTruthy();
    expect(screen.getByRole('heading', { name: /run log/i })).toBeTruthy();
  });

  it('the per-entity agent stays disabled until a record is picked, then posts the entity', async () => {
    render(<AgentsPanel />);

    const runNba = await screen.findByRole('button', { name: /run next best action/i });
    expect((runNba as HTMLButtonElement).disabled).toBe(true);

    fireEvent.change(screen.getByLabelText('Entity type'), { target: { value: 'company' } });
    fireEvent.change(screen.getByLabelText('Record'), { target: { value: 'co_1' } });
    expect((runNba as HTMLButtonElement).disabled).toBe(false);

    // The mock must route the run POST before the click — the handler fires
    // fetch synchronously within the event.
    fetchMock.mockImplementation((url: string) => {
      if (String(url) === '/api/agent/run') {
        return Promise.resolve({
          ok: true,
          status: 200,
          json: async () => ({
            id: 'run_2',
            agent: 'next-best-action',
            input_summary: 'next best action for company co_1',
            output: {
              entity_type: 'company',
              entity_id: 'co_1',
              actions: [
                { action: 'Log a check-in call', rationale: 'No activity in 14 days', priority: 1 },
              ],
            },
            confidence: 0.5,
            created_at: '2026-12-09T10:05:00Z',
          }),
        });
      }

      return Promise.resolve(jsonResponse(url));
    });

    fireEvent.click(runNba);

    await waitFor(() => {
      const runCall = fetchMock.mock.calls.find(([url]) => String(url) === '/api/agent/run');
      expect(runCall).toBeDefined();
    });
    const [, init] = fetchMock.mock.calls.find(
      ([url]) => String(url) === '/api/agent/run',
    ) as unknown as [string, RequestInit];
    expect(init.method).toBe('POST');
    expect(JSON.parse(String(init.body))).toEqual({
      agent: 'next-best-action',
      entity_type: 'company',
      entity_id: 'co_1',
    });

    // The suggestion feed renders the returned actions (scoped — the selected
    // run's detail card renders the same output below the log).
    const feed = await screen.findByRole('region', { name: /suggestion feed/i });
    await waitFor(() => {
      expect(within(feed).getAllByText(/Log a check-in call/i).length).toBeGreaterThan(0);
    });
  });

  it('running a tenant-scan agent posts the agent name and logs the run', async () => {
    render(<AgentsPanel />);

    // Route the run POST before the click — the handler fires fetch
    // synchronously within the event.
    fetchMock.mockImplementation((url: string) => {
      if (String(url) === '/api/agent/run') {
        return Promise.resolve({
          ok: true,
          status: 200,
          json: async () => leadScoreRun,
        });
      }

      return Promise.resolve(jsonResponse(url));
    });

    fireEvent.click(await screen.findByRole('button', { name: /run lead score/i }));

    await waitFor(() => {
      const runCall = fetchMock.mock.calls.find(([url]) => String(url) === '/api/agent/run');
      expect(runCall).toBeDefined();
    });
    const [, init] = fetchMock.mock.calls.find(
      ([url]) => String(url) === '/api/agent/run',
    ) as unknown as [string, RequestInit];
    expect(JSON.parse(String(init.body))).toEqual({ agent: 'lead-score' });

    // The suggestion feed carries the hot/warm/cold summary and the run log
    // row carries agent, input, and confidence.
    const feed = await screen.findByRole('region', { name: /suggestion feed/i });
    await waitFor(() => {
      expect(within(feed).getAllByText(/Scored 1 leads/).length).toBeGreaterThan(0);
    });
    const logRow = await screen.findByText('scored 1 lead(s) from stored data');
    expect(logRow).toBeTruthy();
    expect(screen.getAllByText('60%').length).toBeGreaterThan(0);
  });
});

describe('agents panel — run-log timeline, filters, auto-refresh (issue #63)', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  const seededLeadRun = {
    id: 'run_s1',
    agent: 'lead-score',
    input_summary: 'scored 3 lead(s) from stored data',
    output: { scores: [], summary: { hot: 1, warm: 1, cold: 1, scored: 3 } },
    confidence: 0.7,
    created_at: '2026-12-09T10:00:00Z',
  };

  const seededDealRun = {
    id: 'run_s2',
    agent: 'deal-risk',
    input_summary: 'reviewed 4 open deals for risk',
    output: { risks: [], summary: { reviewed: 4, at_risk: 1, high: 0 } },
    confidence: 0.8,
    created_at: '2026-12-09T11:30:00Z',
  };

  beforeEach(() => {
    sessionStorage.clear();
    sessionStorage.setItem('ef_jwt', 'test-jwt');
    fetchMock = vi.fn((url: string) => Promise.resolve(jsonResponse(url)));
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  function seedRuns(runs: unknown[]) {
    fetchMock.mockImplementation((url: string) => {
      if (String(url).startsWith('/api/agent/runs')) {
        return Promise.resolve({
          ok: true,
          status: 200,
          json: async () => ({ data: runs, meta: { page: 1, limit: 25, total: runs.length } }),
        });
      }

      return Promise.resolve(jsonResponse(url));
    });
  }

  const runsCalls = () =>
    fetchMock.mock.calls.filter(([url]) => String(url).startsWith('/api/agent/runs')).length;

  it('renders the run log as a timeline with agent, input, confidence, and opens the detail on click', async () => {
    seedRuns([seededLeadRun, seededDealRun]);
    render(<AgentsPanel />);

    const log = await screen.findByRole('region', { name: /run log/i });
    await waitFor(() => {
      expect(within(log).getByText('scored 3 lead(s) from stored data')).toBeTruthy();
    });
    expect(within(log).getByText('reviewed 4 open deals for risk')).toBeTruthy();
    expect(within(log).getAllByText('Lead Score').length).toBeGreaterThan(0);
    expect(within(log).getAllByText('Deal Risk').length).toBeGreaterThan(0);
    expect(within(log).getAllByText('70%').length).toBeGreaterThan(0);
    expect(within(log).getAllByText('80%').length).toBeGreaterThan(0);

    fireEvent.click(within(log).getByRole('button', { name: /reviewed 4 open deals for risk/i }));
    expect(within(log).getByText(/input: reviewed 4 open deals for risk/i)).toBeTruthy();
  });

  it('filters the timeline by agent and offers Clear filters on an empty filtered result', async () => {
    seedRuns([seededLeadRun, seededDealRun]);
    render(<AgentsPanel />);

    const log = await screen.findByRole('region', { name: /run log/i });
    await waitFor(() => {
      expect(within(log).getByText('scored 3 lead(s) from stored data')).toBeTruthy();
    });

    fireEvent.change(screen.getByLabelText('Filter by agent'), {
      target: { value: 'deal-risk' },
    });
    expect(within(log).getByText('reviewed 4 open deals for risk')).toBeTruthy();
    expect(within(log).queryByText('scored 3 lead(s) from stored data')).toBeNull();

    fireEvent.change(screen.getByLabelText('Filter by agent'), {
      target: { value: 'next-best-action' },
    });
    expect(within(log).getByText(/no runs match the current filters/i)).toBeTruthy();

    fireEvent.click(within(log).getByRole('button', { name: /clear filters/i }));
    expect(within(log).getByText('scored 3 lead(s) from stored data')).toBeTruthy();
    expect(within(log).getByText('reviewed 4 open deals for risk')).toBeTruthy();
  });

  it('filters the timeline by a free-text query over summaries and agent names', async () => {
    seedRuns([seededLeadRun, seededDealRun]);
    render(<AgentsPanel />);

    const log = await screen.findByRole('region', { name: /run log/i });
    await waitFor(() => {
      expect(within(log).getByText('scored 3 lead(s) from stored data')).toBeTruthy();
    });

    const search = screen.getByLabelText('Search run summaries');
    fireEvent.change(search, { target: { value: 'REVIEWED' } });
    expect(within(log).queryByText('scored 3 lead(s) from stored data')).toBeNull();
    expect(within(log).getByText('reviewed 4 open deals for risk')).toBeTruthy();

    fireEvent.change(search, { target: { value: 'lead score' } });
    expect(within(log).getByText('scored 3 lead(s) from stored data')).toBeTruthy();
    expect(within(log).queryByText('reviewed 4 open deals for risk')).toBeNull();

    fireEvent.change(search, { target: { value: '   ' } });
    expect(within(log).getByText('reviewed 4 open deals for risk')).toBeTruthy();
  });

  it('keeps a dedicated empty state when the run log has no entries yet', async () => {
    render(<AgentsPanel />);

    const log = await screen.findByRole('region', { name: /run log/i });
    await waitFor(() => {
      expect(within(log).getByText(/no runs yet/i)).toBeTruthy();
    });
    expect(within(log).queryByText(/no runs match the current filters/i)).toBeNull();
  });

  it('auto-refreshes /api/agent/runs every 30s while visible, without re-fetching entity options, and pauses on demand', async () => {
    vi.useFakeTimers();
    seedRuns([seededLeadRun]);
    render(<AgentsPanel />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });

    const companyCalls = () =>
      fetchMock.mock.calls.filter(([url]) => String(url).startsWith('/api/companies')).length;
    const base = runsCalls();
    expect(base).toBeGreaterThan(0);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000);
    });
    expect(runsCalls()).toBeGreaterThan(base);
    expect(companyCalls()).toBe(1);

    fireEvent.click(screen.getByRole('button', { name: 'Pause auto-refresh' }));
    const after = runsCalls();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(120_000);
    });
    expect(runsCalls()).toBe(after);

    fireEvent.click(screen.getByRole('button', { name: 'Resume auto-refresh' }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000);
    });
    expect(runsCalls()).toBeGreaterThan(after);
  });

  it('skips background refresh while the tab is hidden and catches up when it becomes visible again', async () => {
    vi.useFakeTimers();
    seedRuns([seededLeadRun]);
    const originalVisibility = document.visibilityState;
    const setVisibility = (value: string) =>
      Object.defineProperty(document, 'visibilityState', {
        value,
        configurable: true,
      });

    try {
      render(<AgentsPanel />);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      const base = runsCalls();

      setVisibility('hidden');
      await act(async () => {
        await vi.advanceTimersByTimeAsync(90_000);
      });
      expect(runsCalls()).toBe(base);

      setVisibility('visible');
      document.dispatchEvent(new Event('visibilitychange'));
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(runsCalls()).toBeGreaterThan(base);
    } finally {
      setVisibility(originalVisibility);
      vi.useRealTimers();
    }
  });

  it('a failed background refresh keeps the last runs, shows a notice, and never remounts the loading skeleton', async () => {
    vi.useFakeTimers();
    seedRuns([seededLeadRun]);
    render(<AgentsPanel />);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });

    const log = screen.getByRole('region', { name: /run log/i });
    expect(within(log).getByText('scored 3 lead(s) from stored data')).toBeTruthy();

    fetchMock.mockImplementation((url: string) => {
      if (String(url).startsWith('/api/agent/runs')) {
        return Promise.reject(new Error('network gone'));
      }

      return Promise.resolve(jsonResponse(url));
    });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000);
    });

    expect(within(log).getByText('scored 3 lead(s) from stored data')).toBeTruthy();
    expect(within(log).getByText(/showing the last loaded runs/i)).toBeTruthy();
    expect(screen.queryByText(/loading agents/i)).toBeNull();
  });
});
