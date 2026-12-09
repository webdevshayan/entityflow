import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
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
