import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import LeadsPage from '@/app/leads/page';
import { BYOK_STORAGE_KEY } from '@/lib/byok';

const pushMock = vi.fn();
const refreshMock = vi.fn();

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: pushMock, refresh: refreshMock }),
  usePathname: () => '/leads',
}));

/**
 * Issue #42 — the leads workspace mounts the Stitch app shell
 * (`entityflow_leads_dashboard`): a 240px sidebar with the EntityFlow wordmark
 * and navigation, a 64px top bar with search + Add Lead + avatar menu, and the
 * `entityflow_ai_assistant` drawer one toggle away. "LLM API Keys" routes to
 * /settings (`entityflow_api_key_settings`); "Log Out" clears the session.
 */

interface Lead {
  id: string;
  name: string;
  company: string;
  email: string;
  status?: string;
}

interface LeadsApiEnvelope {
  data: Lead[];
  meta: { page: number; limit: number; total: number };
}

const ada: Lead = {
  id: 'lead_1',
  name: 'Ada Lovelace',
  company: 'Analytical Engines Ltd',
  email: 'ada@analytical.dev',
};

function apiEnvelope(leads: Lead[], total = leads.length): LeadsApiEnvelope {
  return { data: leads, meta: { page: 1, limit: 10, total } };
}

function okResponse(body: unknown) {
  return { ok: true, status: 200, json: async () => body };
}

describe('leads page — Stitch app shell (issue #42)', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    sessionStorage.clear();
    pushMock.mockClear();
    refreshMock.mockClear();
    fetchMock = vi.fn();
    fetchMock.mockResolvedValue(okResponse(apiEnvelope([ada])));
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('renders the EntityFlow sidebar navigation (Leads active, Upload, Settings)', async () => {
    render(<LeadsPage />);
    await screen.findByText('Ada Lovelace');

    const nav = screen.getByRole('navigation', { name: /main navigation/i });
    expect(nav).toBeTruthy();
    const leadsLink = screen.getByRole('link', { name: /^leads$/i });
    expect(leadsLink.getAttribute('href')).toBe('/leads');
    expect(leadsLink.getAttribute('aria-current')).toBe('page');
    const uploadLink = screen.getByRole('link', { name: /^upload$/i });
    expect(uploadLink.getAttribute('href')).toBe('/leads/upload');
    const settingsLink = screen.getByRole('link', { name: /^settings$/i });
    expect(settingsLink.getAttribute('href')).toBe('/settings');
  });

  it('top bar carries the search field and the Add Lead action opens a working modal', async () => {
    render(<LeadsPage />);
    await screen.findByText('Ada Lovelace');

    expect(screen.getByLabelText(/search leads/i)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /add lead/i }));
    const dialog = await screen.findByRole('dialog', { name: /add lead/i });
    expect(dialog).toBeTruthy();

    fireEvent.change(within(dialog).getByLabelText(/full name/i), {
      target: { value: 'Grace Hopper' },
    });
    fireEvent.change(within(dialog).getByLabelText(/company/i), {
      target: { value: 'Navy Systems Inc' },
    });
    fireEvent.change(within(dialog).getByLabelText(/email/i), {
      target: { value: 'grace@navy.mil' },
    });
    fireEvent.click(within(dialog).getByRole('button', { name: /^add lead$/i }));

    await waitFor(() => {
      const createCall = fetchMock.mock.calls.find(([url]) => String(url) === '/api/leads');
      expect(createCall).toBeDefined();
    });
    const [, init] = fetchMock.mock.calls.find(
      ([callUrl]) => String(callUrl) === '/api/leads',
    ) as unknown as [string, RequestInit];
    expect(init.method).toBe('POST');
    expect(JSON.parse(String(init.body))).toEqual({
      name: 'Grace Hopper',
      company: 'Navy Systems Inc',
      email: 'grace@navy.mil',
    });
  });

  it('account menu links to the LLM API Keys settings and Log Out clears the session', async () => {
    sessionStorage.setItem('ef_jwt', 'test-jwt');
    render(<LeadsPage />);
    await screen.findByText('Ada Lovelace');

    // The trigger is a neutral Account control — the shell has no identity
    // data, so no persona is rendered.
    fireEvent.click(screen.getByRole('button', { name: /account/i }));

    const keysLink = screen.getByRole('link', { name: /llm api keys/i });
    expect(keysLink.getAttribute('href')).toBe('/settings');

    fireEvent.click(screen.getByRole('button', { name: /log out/i }));
    await waitFor(() => expect(pushMock).toHaveBeenCalledWith('/login'));
    expect(sessionStorage.getItem('ef_jwt')).toBeNull();
  });

  it('account menu closes on Escape and no hardcoded persona is rendered', async () => {
    sessionStorage.setItem('ef_jwt', 'test-jwt');
    render(<LeadsPage />);
    await screen.findByText('Ada Lovelace');

    fireEvent.click(screen.getByRole('button', { name: /account/i }));
    expect(screen.getByRole('link', { name: /llm api keys/i })).toBeTruthy();

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('link', { name: /llm api keys/i })).toBeNull();

    // The old hardcoded identity and workspace name must not come back.
    expect(screen.queryByText(/alex chen/i)).toBeNull();
    expect(screen.queryByText(/acme ai/i)).toBeNull();
    expect(screen.getByText(/entityflow workspace/i)).toBeTruthy();
  });

  it('the AI Assistant drawer opens from the top bar and closes again', async () => {
    sessionStorage.setItem(BYOK_STORAGE_KEY, 'sk-test');
    render(<LeadsPage />);
    await screen.findByText('Ada Lovelace');

    fireEvent.click(screen.getByRole('button', { name: /open ai assistant/i }));

    const drawer = screen.getByRole('complementary', { name: /ai assistant/i });
    expect(drawer).toBeTruthy();
    expect(screen.getByText(/connected/i)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /close ai assistant/i }));
    expect(screen.queryByRole('complementary', { name: /ai assistant/i })).toBeNull();
  });
});
