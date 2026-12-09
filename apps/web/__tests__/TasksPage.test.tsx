import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import TasksPage from '@/app/tasks/page';

const pushMock = vi.fn();

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: pushMock, back: vi.fn() }),
  usePathname: () => '/tasks',
}));

/**
 * The tasks workspace: server-side filtered list (GET /api/tasks?status=&type=),
 * one-tap completion (PATCH), and creation (POST). Filters travel to the API —
 * the counts stay honest instead of being masked client-side.
 */

const openTasksEnvelope = {
  data: [
    {
      id: 'tk_1',
      type: 'call',
      subject: 'Intro call with Grace',
      due_date: '2026-12-12',
      assigned_to: 'Shayan',
      status: 'open',
      entity_type: 'lead',
      entity_id: 'ld_1',
      created_at: '2026-12-09T09:00:00Z',
    },
    {
      id: 'tk_2',
      type: 'email',
      subject: 'Send proposal to Acme',
      status: 'open',
      created_at: '2026-12-09T09:30:00Z',
    },
  ],
  meta: { page: 1, limit: 100, total: 2 },
};

const emptyEnvelope = { data: [], meta: { page: 1, limit: 100, total: 0 } };

const companiesEnvelope = {
  data: [{ id: 'co_1', name: 'Acme Systems', created_at: '2026-01-01T00:00:00Z' }],
  meta: { page: 1, limit: 50, total: 1 },
};
const contactsEnvelope = { data: [], meta: { page: 1, limit: 100, total: 0 } };
const dealsEnvelope = { data: [], meta: { page: 1, limit: 100, total: 0 } };
const leadsEnvelope = {
  data: [{ id: 'ld_1', name: 'Grace Hopper', company: 'Navy', email: 'grace@navy.mil' }],
  meta: { page: 1, limit: 100, total: 1 },
};

function jsonResponse(url: string, init?: RequestInit) {
  const urlText = String(url);
  if (init?.method === 'PATCH') {
    const body = JSON.parse(String(init.body)) as { status?: string };
    return {
      ok: true,
      status: 200,
      json: async () => ({
        id: 'tk_1',
        type: 'call',
        subject: 'Intro call with Grace',
        status: body.status ?? 'done',
        created_at: '2026-12-09T09:00:00Z',
      }),
    };
  }
  if (init?.method === 'POST') {
    const body = JSON.parse(String(init.body)) as Record<string, unknown>;
    return {
      ok: true,
      status: 201,
      json: async () => ({
        id: 'tk_new',
        type: body.type ?? 'note',
        subject: body.subject ?? 'New task',
        status: 'open',
        created_at: '2026-12-09T10:00:00Z',
      }),
    };
  }
  if (urlText.includes('status=open') || urlText === '/api/tasks?page=1&limit=100') {
    return { ok: true, status: 200, json: async () => openTasksEnvelope };
  }
  if (urlText.startsWith('/api/tasks')) {
    return { ok: true, status: 200, json: async () => emptyEnvelope };
  }
  if (urlText.startsWith('/api/companies')) {
    return { ok: true, status: 200, json: async () => companiesEnvelope };
  }
  if (urlText.startsWith('/api/contacts')) {
    return { ok: true, status: 200, json: async () => contactsEnvelope };
  }
  if (urlText.startsWith('/api/deals')) {
    return { ok: true, status: 200, json: async () => dealsEnvelope };
  }
  if (urlText.startsWith('/api/leads')) {
    return { ok: true, status: 200, json: async () => leadsEnvelope };
  }

  return { ok: true, status: 200, json: async () => ({}) };
}

describe('tasks workspace — filtered queue, completion, creation', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    sessionStorage.clear();
    sessionStorage.setItem('ef_jwt', 'test-jwt');
    pushMock.mockClear();
    fetchMock = vi.fn((url: string, init?: RequestInit) =>
      Promise.resolve(jsonResponse(url, init)),
    );
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('lists open tasks with type, due date, assignee, and a link to the owning lead', async () => {
    render(<TasksPage />);

    expect(await screen.findByText('Intro call with Grace')).toBeTruthy();
    expect(screen.getByText('Send proposal to Acme')).toBeTruthy();
    expect(screen.getByText('2026-12-12')).toBeTruthy();
    expect(screen.getByText('Shayan')).toBeTruthy();

    const linked = screen.getByRole('link', { name: /lead ld_1/i });
    expect(linked.getAttribute('href')).toBe('/leads/ld_1');
  });

  it('the status filter travels to the API as a query parameter', async () => {
    render(<TasksPage />);
    await screen.findByText('Intro call with Grace');

    fireEvent.change(screen.getByLabelText(/filter tasks by status/i), {
      target: { value: 'done' },
    });

    await waitFor(() => {
      const listCall = fetchMock.mock.calls
        .filter(([url]) => String(url).startsWith('/api/tasks?'))
        .map(([url]) => String(url));
      expect(listCall.some((url) => url.includes('status=done'))).toBe(true);
    });
  });

  it('toggling done PATCHes the task and removes it from the open view', async () => {
    render(<TasksPage />);
    await screen.findByText('Intro call with Grace');

    fireEvent.click(screen.getByRole('button', { name: /mark intro call with grace done/i }));

    await waitFor(() => {
      const patchCall = fetchMock.mock.calls.find(
        ([url, init]) => String(url) === '/api/tasks/tk_1' && init?.method === 'PATCH',
      );
      expect(patchCall).toBeDefined();
    });
    const [, init] = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/api/tasks/tk_1' && init?.method === 'PATCH',
    ) as unknown as [string, RequestInit];
    expect(JSON.parse(String(init.body))).toEqual({ status: 'done' });

    await waitFor(() => {
      expect(screen.queryByText('Intro call with Grace')).toBeNull();
    });
  });

  it('creates a task through the dialog with type, subject, due date, and assignee', async () => {
    render(<TasksPage />);
    await screen.findByText('Intro call with Grace');

    fireEvent.click(screen.getByRole('button', { name: /new task/i }));
    const dialog = await screen.findByRole('dialog', { name: /new task/i });

    fireEvent.change(within(dialog).getByLabelText('Type'), { target: { value: 'email' } });
    fireEvent.change(within(dialog).getByLabelText('Subject'), {
      target: { value: 'Send follow-up deck' },
    });
    fireEvent.change(within(dialog).getByLabelText(/due date/i), {
      target: { value: '2026-12-15' },
    });
    fireEvent.change(within(dialog).getByLabelText(/assigned to/i), { target: { value: 'Ada' } });
    fireEvent.click(within(dialog).getByRole('button', { name: /create task/i }));

    await waitFor(() => {
      const postCall = fetchMock.mock.calls.find(
        ([url, init]) => String(url) === '/api/tasks' && init?.method === 'POST',
      );
      expect(postCall).toBeDefined();
    });
    const [, init] = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/api/tasks' && init?.method === 'POST',
    ) as unknown as [string, RequestInit];
    expect(JSON.parse(String(init.body))).toEqual({
      type: 'email',
      subject: 'Send follow-up deck',
      due_date: '2026-12-15',
      assigned_to: 'Ada',
    });
  });
});
