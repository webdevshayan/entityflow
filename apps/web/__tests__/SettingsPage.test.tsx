import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import SettingsPage from '@/app/settings/page';
import { resolveLeads } from '@/lib/ai';
import { BYOK_STORAGE_KEY } from '@/lib/byok';

const pushMock = vi.fn();

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: pushMock, back: vi.fn() }),
}));

/**
 * Issue #42 — the LLM API key surface follows the
 * `entityflow_api_key_settings` Stitch design: a modal ("Settings") over the
 * dimmed workspace with the key input, a visibility toggle and the
 * valid/required indicator. Every #9 security contract is kept: the key lives
 * in sessionStorage only, never in localStorage or cookies, never rendered
 * back into the DOM, never sent anywhere except as the X-LLM-API-Key header.
 */

// Shape-valid fixture (#51): the surface names the two prefixes it accepts
// (OpenRouter sk-or-, Gemini AIza), so the fixture must look like a real key.
const TEST_KEY = 'sk-or-test-abc123';

function typeAndSave(key: string) {
  const input = screen.getByLabelText('API Key') as HTMLInputElement;
  fireEvent.change(input, { target: { value: key } });
  fireEvent.click(screen.getByRole('button', { name: /save key/i }));
}

describe('settings page — LLM API key modal (issue #42, keeps the #9 contracts)', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    sessionStorage.clear();
    localStorage.clear();
    document.cookie = '';
    pushMock.mockClear();
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('renders the Settings dialog with the #9 DoD storage-policy copy and a masked key input', () => {
    render(<SettingsPage />);

    const dialog = screen.getByRole('dialog', { name: /llm api key/i });
    expect(dialog).toBeTruthy();
    expect(screen.getByRole('heading', { name: /^settings$/i })).toBeTruthy();
    const input = screen.getByLabelText('API Key') as HTMLInputElement;
    expect(dialog.contains(input)).toBe(true);
    expect(input.getAttribute('type')).toBe('password');
    // The #9 DoD copy states where the key lives and when it dies — verbatim.
    expect(screen.getByText(/stored only in this browser tab's sessionStorage/i)).toBeTruthy();
    expect(screen.getByText(/never on our servers/i)).toBeTruthy();
    expect(screen.getByText(/x-llm-api-key header/i)).toBeTruthy();
    expect(screen.getByText(/Remove key deletes it immediately/i)).toBeTruthy();
    expect(screen.getByText(/closing this tab also erases it/i)).toBeTruthy();
    expect(screen.getByText(/api key required to use ai features/i)).toBeTruthy();
  });

  it('visibility toggle switches the input between password and text', () => {
    render(<SettingsPage />);

    const input = screen.getByLabelText('API Key') as HTMLInputElement;
    fireEvent.click(screen.getByRole('button', { name: /toggle api key visibility/i }));
    expect(input.getAttribute('type')).toBe('text');
    fireEvent.click(screen.getByRole('button', { name: /toggle api key visibility/i }));
    expect(input.getAttribute('type')).toBe('password');
  });

  it('a typed draft never claims validity — only a saved key shows "Key saved"', () => {
    render(<SettingsPage />);

    expect(screen.getByText(/api key required to use ai features/i)).toBeTruthy();
    fireEvent.change(screen.getByLabelText('API Key'), { target: { value: TEST_KEY } });
    // Validity is unknowable client-side (#9 forbids fetch-on-save): a typed
    // draft must not flip to a green "valid" state.
    expect(screen.queryByText(/api key is valid/i)).toBeNull();
    expect(screen.queryByText(/key saved/i)).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: /save key/i }));
    expect(screen.getByText(/key saved/i)).toBeTruthy();
    expect(screen.queryByText(/api key is valid/i)).toBeNull();
  });

  it('save is disabled while the draft cannot be a key, with a clear shape error (#51)', () => {
    render(<SettingsPage />);

    const save = screen.getByRole('button', { name: /save key/i }) as HTMLButtonElement;

    // Empty draft: save is disabled and the required hint is the error.
    expect(save.disabled).toBe(true);
    expect(screen.getByText(/api key required to use ai features/i)).toBeTruthy();

    // Malformed draft: still disabled, plus a shape error naming both prefixes.
    fireEvent.change(screen.getByLabelText('API Key'), { target: { value: 'not-a-real-key' } });
    expect(save.disabled).toBe(true);
    expect(screen.getByText(/key shape looks wrong/i)).toBeTruthy();

    // Well-formed draft: enabled, shape error gone, and still no validity claim.
    fireEvent.change(screen.getByLabelText('API Key'), { target: { value: TEST_KEY } });
    expect(save.disabled).toBe(false);
    expect(screen.queryByText(/key shape looks wrong/i)).toBeNull();
    expect(screen.queryByText(/api key is valid/i)).toBeNull();
  });

  it('a refused draft stores nothing and never claims saved (#51)', () => {
    render(<SettingsPage />);

    fireEvent.change(screen.getByLabelText('API Key'), { target: { value: 'garbage-draft' } });
    fireEvent.click(screen.getByRole('button', { name: /save key/i }));

    expect(sessionStorage.getItem(BYOK_STORAGE_KEY)).toBeNull();
    expect(screen.queryByText(/key saved/i)).toBeNull();
    expect(screen.queryByText(/api key is valid/i)).toBeNull();
  });

  it('saving stores the key in sessionStorage only — not localStorage, not cookies, no fetch', () => {
    render(<SettingsPage />);
    document.cookie = 'sentinel=1';

    typeAndSave(TEST_KEY);

    expect(sessionStorage.getItem(BYOK_STORAGE_KEY)).toBe(TEST_KEY);
    expect(localStorage.getItem(BYOK_STORAGE_KEY)).toBeNull();
    expect(document.cookie).toBe('sentinel=1');
    expect((globalThis.fetch as ReturnType<typeof vi.fn>).mock.calls).toHaveLength(0);
  });

  it('the key is never rendered; a refresh keeps it masked; a fresh session prompts again', () => {
    render(<SettingsPage />);
    typeAndSave(TEST_KEY);

    // Never in the DOM after save — masked indicator instead.
    expect(document.body.textContent).not.toContain(TEST_KEY);
    expect(screen.getByText(/key saved/i)).toBeTruthy();

    // "Refresh": a fresh mount with the same sessionStorage keeps the key
    // available but still masked.
    cleanup();
    render(<SettingsPage />);
    expect(screen.getByText(/key saved/i)).toBeTruthy();
    expect(document.body.textContent).not.toContain(TEST_KEY);

    // A page that never saved a key shows the masked prompt again.
    sessionStorage.clear();
    cleanup();
    render(<SettingsPage />);
    const input = screen.getByLabelText('API Key') as HTMLInputElement;
    expect(input.getAttribute('type')).toBe('password');
    expect(screen.queryByText(/key saved/i)).toBeNull();
  });

  it('Remove key clears sessionStorage and stops attaching the header on later calls', async () => {
    render(<SettingsPage />);
    typeAndSave(TEST_KEY);
    fireEvent.click(screen.getByRole('button', { name: /remove key/i }));

    expect(sessionStorage.getItem(BYOK_STORAGE_KEY)).toBeNull();

    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ entities: [] }) });
    vi.stubGlobal('fetch', fetchMock);
    await resolveLeads(['lead-1']);

    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(init.headers as Record<string, string>).not.toHaveProperty('X-LLM-API-Key');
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

  it('Cancel closes the dialog and returns to the workspace', async () => {
    render(<SettingsPage />);

    fireEvent.click(screen.getByRole('button', { name: /^cancel$/i }));

    await waitFor(() => expect(pushMock).toHaveBeenCalledWith('/leads'));
  });
});
