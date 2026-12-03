import { cleanup } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { aiHeaders, resolveLeads } from '../lib/ai';
import { BYOK_STORAGE_KEY } from '../lib/byok';

/**
 * Test-first contract for the review fix on PR #28 (issue #9 chain):
 * every AI call sits behind auth.RequireAuth on the backend, so aiHeaders()
 * must carry the tenant JWT (Authorization: Bearer <jwt>) from sessionStorage
 * ("ef_jwt", the same store lib/leads.ts uses on the leads chain) alongside
 * the BYOK X-LLM-API-Key header. Without a session the Authorization header
 * is absent; without a saved key the BYOK header stays absent.
 */

const JWT = 'jwt-token-abc';
const KEY = 'sk-test-abc123';

beforeEach(() => {
  sessionStorage.clear();
  vi.stubGlobal('fetch', vi.fn());
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('aiHeaders — tenant JWT + BYOK (PR #28 review fix)', () => {
  it('attaches the tenant JWT when a session token is stored', () => {
    sessionStorage.setItem('ef_jwt', JWT);

    expect(aiHeaders()).toEqual({ Authorization: `Bearer ${JWT}` });
  });

  it('attaches both the tenant JWT and the BYOK key when both are present', () => {
    sessionStorage.setItem('ef_jwt', JWT);
    sessionStorage.setItem(BYOK_STORAGE_KEY, KEY);

    expect(aiHeaders()).toEqual({
      Authorization: `Bearer ${JWT}`,
      'X-LLM-API-Key': KEY,
    });
  });

  it('omits the Authorization header when logged out and the BYOK header without a key', () => {
    expect(aiHeaders()).toEqual({});

    sessionStorage.setItem(BYOK_STORAGE_KEY, KEY);

    expect(aiHeaders()).toEqual({ 'X-LLM-API-Key': KEY });
  });

  it('resolveLeads sends the tenant JWT alongside the BYOK header', async () => {
    sessionStorage.setItem('ef_jwt', JWT);
    sessionStorage.setItem(BYOK_STORAGE_KEY, KEY);
    const fetchMock = vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => ({
      ok: true,
      status: 200,
      json: async () => ({ entities: [] }),
    }));
    vi.stubGlobal('fetch', fetchMock);

    await resolveLeads(['lead-1']);

    const init = fetchMock.mock.calls[0][1] as RequestInit;
    expect(init.headers).toMatchObject({
      Authorization: `Bearer ${JWT}`,
      'X-LLM-API-Key': KEY,
    });
  });
});
