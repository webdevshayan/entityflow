import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import LoginPage from '../app/login/page';
import { clearToken, getToken, setToken } from '../lib/auth';

const pushMock = vi.fn();

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: pushMock }),
}));

function jsonBody(payload: unknown, status: number): Response {
  return new Response(JSON.stringify(payload), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function fillForm(email: string, password: string) {
  fireEvent.change(screen.getByLabelText(/email/i), { target: { value: email } });
  fireEvent.change(screen.getByLabelText(/password/i), { target: { value: password } });
}

/**
 * Issue #42: the login surface follows the `entityflow_login` Stitch design —
 * a split screen with the brand story on the left and the credentials form on
 * the right. The design's copy replaces the old one ("Log in to EntityFlow",
 * button "Log In"); every behavioral contract from the #3 chain is kept.
 */
describe('login page', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    clearToken();
    pushMock.mockClear();
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup(); // vitest runs without globals: true, so RTL's auto-cleanup never registers
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    clearToken();
  });

  it('renders the brand headline, the form heading, email, password, and submit button', () => {
    render(<LoginPage />);

    expect(screen.getByRole('heading', { name: /resolve your data/i })).toBeTruthy();
    expect(screen.getByRole('heading', { name: /log in to entityflow/i })).toBeTruthy();
    expect(screen.getByLabelText(/email/i)).toBeTruthy();
    expect(screen.getByLabelText(/password/i)).toBeTruthy();
    expect(screen.getByRole('button', { name: /log in/i })).toBeTruthy();
  });

  it('ships no unverifiable compliance claims and no dead anchor links', () => {
    render(<LoginPage />);

    // "SOC2 Type II Certified" and "EntityFlow Enterprise v2.4" were the
    // old footer claims — nothing certifies the product yet, so the footer
    // is now a plain copyright line.
    expect(screen.queryByText(/soc2/i)).toBeNull();
    expect(screen.queryByText(/certified/i)).toBeNull();
    expect(screen.queryByText(/enterprise v/i)).toBeNull();
    // Dead in-page anchors: forgot-password does not exist (no email flow yet).
    expect(screen.queryByText(/forgot password/i)).toBeNull();
    expect(document.querySelectorAll('a[href^="#"]').length).toBe(0);
  });

  it('links to the register page for new accounts', () => {
    render(<LoginPage />);

    const link = screen.getByRole('link', { name: /create an account/i });
    expect(link.getAttribute('href')).toBe('/register');
  });

  it('posts the entered credentials to /api/auth/login', async () => {
    fetchMock.mockResolvedValue(jsonBody({ token: 'jwt-token' }, 200));
    render(<LoginPage />);
    fillForm('ada@example.com', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /log in/i }));

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    expect(fetchMock).toHaveBeenCalledWith('/api/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email: 'ada@example.com', password: 'correct horse battery' }),
    });
  });

  it('stores the token in memory and routes to /leads on success', async () => {
    fetchMock.mockResolvedValue(jsonBody({ token: 'jwt-token' }, 200));
    render(<LoginPage />);
    fillForm('ada@example.com', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /log in/i }));

    await waitFor(() => expect(pushMock).toHaveBeenCalledWith('/leads'));
    expect(getToken()).toBe('jwt-token');
  });

  it('shows a visible alert with the invalid-credentials error on 401', async () => {
    fetchMock.mockResolvedValue(jsonBody({ error: 'invalid_credentials' }, 401));
    render(<LoginPage />);
    fillForm('ada@example.com', 'not the password');

    fireEvent.click(screen.getByRole('button', { name: /log in/i }));

    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Invalid email or password');
    expect(getToken()).toBe('');
    expect(pushMock).not.toHaveBeenCalled();
  });

  it('disables the submit button and shows a spinner while the request is pending', async () => {
    let resolveFetch!: (response: Response) => void;
    fetchMock.mockReturnValue(
      new Promise<Response>((resolve) => {
        resolveFetch = resolve;
      }),
    );
    render(<LoginPage />);
    fillForm('ada@example.com', 'correct horse battery');
    const button = screen.getByRole('button', { name: /log in/i }) as HTMLButtonElement;

    fireEvent.click(button);

    expect(button.disabled).toBe(true);
    expect(screen.getByText(/signing in/i)).toBeTruthy();

    resolveFetch(jsonBody({ token: 'jwt-token' }, 200));
    await waitFor(() => expect(pushMock).toHaveBeenCalledWith('/leads'));
    expect(button.disabled).toBe(false);
  });

  it('does not call fetch when the email or password is empty', () => {
    render(<LoginPage />);

    fillForm('', 'correct horse battery');
    fireEvent.click(screen.getByRole('button', { name: /log in/i }));
    expect(fetchMock).not.toHaveBeenCalled();

    fillForm('ada@example.com', '');
    fireEvent.click(screen.getByRole('button', { name: /log in/i }));
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('never writes the token to localStorage', async () => {
    const setItemSpy = vi.spyOn(window.localStorage, 'setItem');
    fetchMock.mockResolvedValue(jsonBody({ token: 'jwt-token' }, 200));
    render(<LoginPage />);
    fillForm('ada@example.com', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /log in/i }));

    await waitFor(() => expect(pushMock).toHaveBeenCalledWith('/leads'));
    expect(setItemSpy).not.toHaveBeenCalled();
  });

  it('mirrors the session token into sessionStorage[ef_jwt] for main-side consumers', async () => {
    fetchMock.mockResolvedValue(jsonBody({ token: 'jwt-token' }, 200));
    render(<LoginPage />);
    fillForm('ada@example.com', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /log in/i }));

    await waitFor(() => expect(pushMock).toHaveBeenCalledWith('/leads'));
    expect(window.sessionStorage.getItem('ef_jwt')).toBe('jwt-token');
  });

  it('getToken falls back to the mirrored session token', () => {
    setToken('jwt-token');
    expect(getToken()).toBe('jwt-token');

    window.sessionStorage.setItem('ef_jwt', 'mirrored-token');
    // Simulate a module-state reset (e.g. a hard reload in a fresh test module):
    // the in-memory token is gone but the tab-scoped mirror survives.
    setToken('');
    window.sessionStorage.setItem('ef_jwt', 'mirrored-token');
    expect(getToken()).toBe('mirrored-token');
  });

  it('clearToken removes the mirrored session token', () => {
    setToken('jwt-token');
    clearToken();
    expect(window.sessionStorage.getItem('ef_jwt')).toBeNull();
    expect(getToken()).toBe('');
  });
});

/**
 * Issue #50: the form is `noValidate`, so native `type="email"` checking never
 * runs — a malformed address currently goes straight to the API. These tests
 * pin the client-side format gate: visible, accessible alert; no fetch; and
 * the alert clears once the address is corrected.
 */
describe('login page — client-side email validation (issue #50)', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    clearToken();
    pushMock.mockClear();
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    clearToken();
  });

  it('shows an email format alert and does not call fetch for a malformed address', () => {
    render(<LoginPage />);
    fillForm('not-an-email', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /log in/i }));

    const alert = screen.getByRole('alert');
    expect(alert.textContent).toMatch(/valid email/i);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('clears the alert and signs in once the address is corrected', async () => {
    fetchMock.mockResolvedValue(jsonBody({ token: 'jwt-token' }, 200));
    render(<LoginPage />);
    fillForm('not-an-email', 'correct horse battery');
    fireEvent.click(screen.getByRole('button', { name: /log in/i }));
    expect(screen.getByRole('alert').textContent).toMatch(/valid email/i);

    fireEvent.change(screen.getByLabelText(/email/i), { target: { value: 'ada@example.com' } });
    fireEvent.click(screen.getByRole('button', { name: /log in/i }));

    await waitFor(() => expect(pushMock).toHaveBeenCalledWith('/leads'));
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
