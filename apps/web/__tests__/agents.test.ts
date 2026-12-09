import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { fetchAgentRuns, parseRunOutput, runAgent, type AgentRun } from '@/lib/agents';

/**
 * lib/agents.ts contract tests: the dispatcher posts the tenant auth header
 * with the agent kind (and stall params only when sent), the run log client
 * derives totalPages, and parseRunOutput never throws on corrupt output.
 */

beforeEach(() => {
  sessionStorage.setItem('ef_jwt', 'test-jwt');
});

afterEach(() => {
  sessionStorage.clear();
  vi.restoreAllMocks();
});

describe('runAgent', () => {
  it('posts the kind and auth header, returns run + results', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        run: {
          id: 'r-1',
          agent: 'deal_risk',
          input_summary: '',
          output: '[]',
          confidence: 0.9,
          created_at: '2026-12-09T00:00:00Z',
        },
        results: { deal_risk: [] },
      }),
    });
    vi.stubGlobal('fetch', fetchMock);

    const out = await runAgent('deal_risk', { stall_days: 14 });
    expect(out.run.id).toBe('r-1');
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/api/agent/run');
    expect(init.method).toBe('POST');
    expect(init.headers.Authorization).toBe('Bearer test-jwt');
    expect(JSON.parse(init.body)).toEqual({ kind: 'deal_risk', params: { stall_days: 14 } });
  });

  it('omits params entirely when no stall_days is given', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        run: {
          id: 'r-1',
          agent: 'lead_scoring',
          input_summary: '',
          output: '[]',
          confidence: 0,
          created_at: '',
        },
        results: {},
      }),
    });
    vi.stubGlobal('fetch', fetchMock);

    await runAgent('lead_scoring');
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ kind: 'lead_scoring' });
  });

  it('throws AgentApiError with the status on failure', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 422 }));
    await expect(runAgent('deal_risk')).rejects.toMatchObject({
      name: 'AgentApiError',
      status: 422,
    });
  });
});

describe('fetchAgentRuns', () => {
  it('derives the envelope from meta like every other list client', async () => {
    const run: AgentRun = {
      id: 'r-1',
      agent: 'deal_risk',
      input_summary: 'kind=deal_risk',
      output: '[]',
      confidence: 0.9,
      created_at: '2026-12-09T00:00:00Z',
    };
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({ data: [run], meta: { page: 1, limit: 25, total: 26 } }),
      }),
    );

    const envelope = await fetchAgentRuns();
    expect(envelope.data).toHaveLength(1);
    expect(envelope.totalPages).toBe(2);
  });
});

describe('parseRunOutput', () => {
  const run: AgentRun = {
    id: 'r-1',
    agent: 'deal_risk',
    input_summary: '',
    output: '[{"deal_id":"d-1","risk":"high"}]',
    confidence: 0.9,
    created_at: '',
  };

  it('decodes the stored output JSON', () => {
    const parsed = parseRunOutput<Array<{ deal_id: string; risk: string }>>(run);
    expect(parsed).toEqual([{ deal_id: 'd-1', risk: 'high' }]);
  });

  it('returns null for empty, undefined, and corrupt output', () => {
    expect(parseRunOutput({ ...run, output: '' })).toBeNull();
    expect(parseRunOutput(undefined)).toBeNull();
    expect(parseRunOutput({ ...run, output: 'not json at all' })).toBeNull();
  });
});
