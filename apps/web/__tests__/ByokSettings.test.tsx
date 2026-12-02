import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import Home from '../app/page';
import { resolveLeads } from '../lib/ai';
import { BYOK_STORAGE_KEY } from '../lib/byok';

/**
 * Test-first contract for issue #9 — Web BYOK Settings UI.
 * The user's LLM key lives in sessionStorage under ef.llm.key only, is
 * attached to AI calls as X-LLM-API-Key, is never persisted server-side and
 * never rendered into the DOM. No localStorage, no cookies, no fetch on save.
 */

const TEST_KEY = 'sk-test-abc123';

// The page must expose the settings entry point; openSettings returns the dialog.
async function openSettings() {
  fireEvent.click(screen.getByRole('button', { name: /settings/i }));

  return screen.findByRole('dialog', { name: /llm api key/i });
}

function typeAndSave(key: string) {
  const input = screen.getByLabelText(/llm api key/i) as HTMLInputElement;
  fireEvent.change(input, { target: { value: key } });
  fireEvent.click(screen.getByRole('button', { name: /save key/i }));
}

beforeEach(() => {
  sessionStorage.clear();
  localStorage.clear();
  document.cookie = '';
  vi.stubGlobal('fetch', vi.fn());
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('BYOK settings (issue #9)', () => {
  it('opens a modal whose LLM API key input is masked', async () => {
    render(<Home />);
    const dialog = await openSettings();

    const input = screen.getByLabelText(/llm api key/i) as HTMLInputElement;
    expect(dialog.contains(input)).toBe(true);
    expect(input.getAttribute('type')).toBe('password');
  });

  it('saving stores the key in sessionStorage only — not localStorage, not cookies, no fetch', async () => {
    render(<Home />);
    await openSettings();
    document.cookie = 'sentinel=1';

    typeAndSave(TEST_KEY);

    expect(sessionStorage.getItem(BYOK_STORAGE_KEY)).toBe(TEST_KEY);
    expect(localStorage.getItem(BYOK_STORAGE_KEY)).toBeNull();
    expect(document.cookie).toBe('sentinel=1');
    expect(globalThis.fetch).not.toHaveBeenCalled();
  });

  it('never fires a request to persist the key server-side', async () => {
    render(<Home />);
    await openSettings();

    typeAndSave(TEST_KEY);

    const fetchMock = globalThis.fetch as ReturnType<typeof vi.fn>;
    expect(fetchMock.mock.calls).toHaveLength(0);
  });

  it('AI API calls attach the X-LLM-API-Key header once the key is saved', async () => {
    sessionStorage.setItem(BYOK_STORAGE_KEY, TEST_KEY);
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ entities: [] }) });
    vi.stubGlobal('fetch', fetchMock);

    await resolveLeads(['lead-1']);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('/api/resolve');
    expect(init.method).toBe('POST');
    const headers = init.headers as Record<string, string>;
    expect(headers['X-LLM-API-Key']).toBe(TEST_KEY);
  });

  it('Remove key clears sessionStorage and stops attaching the header on later calls', async () => {
    render(<Home />);
    await openSettings();
    typeAndSave(TEST_KEY);
    fireEvent.click(screen.getByRole('button', { name: /remove key/i }));

    expect(sessionStorage.getItem(BYOK_STORAGE_KEY)).toBeNull();

    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ entities: [] }) });
    vi.stubGlobal('fetch', fetchMock);
    await resolveLeads(['lead-1']);

    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(init.headers as Record<string, string>).not.toHaveProperty('X-LLM-API-Key');
  });

  it('the key is never rendered; a refresh keeps it masked; a fresh session prompts again', async () => {
    render(<Home />);
    await openSettings();
    typeAndSave(TEST_KEY);

    // Never in the DOM after save — masked indicator instead.
    expect(document.body.textContent).not.toContain(TEST_KEY);
    expect(screen.getByText(/key saved/i)).toBeTruthy();

    // "Refresh": a fresh mount with the same sessionStorage keeps the key
    // available but still masked.
    cleanup();
    render(<Home />);
    await openSettings();
    expect(screen.getByText(/key saved/i)).toBeTruthy();
    expect(document.body.textContent).not.toContain(TEST_KEY);

    // A page that never saved a key shows the masked prompt again.
    sessionStorage.clear();
    cleanup();
    render(<Home />);
    await openSettings();
    const input = screen.getByLabelText(/llm api key/i) as HTMLInputElement;
    expect(input.getAttribute('type')).toBe('password');
    expect(screen.queryByText(/key saved/i)).toBeNull();
  });
});
