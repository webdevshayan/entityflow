import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import RegisterPage from '../app/register/page';
import { clearToken, getToken } from '../lib/auth';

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
 * Owner order (Shayan, 2026-12-09 chat): "create register and login." The
 * register surface mirrors the login design and chains POST /api/auth/register
 * (create, anti-enumeration 201) into POST /api/auth/login (session token) so
 * a new account lands directly in the workspace.
 */
describe('register page', () => {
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

  it('renders the form heading, email, password, and submit button', () => {
    render(<RegisterPage />);

    expect(screen.getByRole('heading', { name: /create your account/i })).toBeTruthy();
    expect(screen.getByLabelText(/email/i)).toBeTruthy();
    expect(screen.getByLabelText(/password/i)).toBeTruthy();
    expect(screen.getByRole('button', { name: /create account/i })).toBeTruthy();
  });

  it('links back to the login page', () => {
    render(<RegisterPage />);

    const link = screen.getByRole('link', { name: /log in/i });
    expect(link.getAttribute('href')).toBe('/login');
  });

  it('rejects short passwords locally without a network call', () => {
    render(<RegisterPage />);
    fillForm('ada@example.com', 'short');

    fireEvent.click(screen.getByRole('button', { name: /create account/i }));

    const alert = screen.getByRole('alert');
    expect(alert.textContent).toContain('at least 8 characters');
    expect(fetchMock).not.toHaveBeenCalled();
    expect(pushMock).not.toHaveBeenCalled();
  });

  it('rejects malformed emails locally without a network call', () => {
    render(<RegisterPage />);
    fillForm('not-an-email', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /create account/i }));

    expect(screen.getByRole('alert').textContent).toContain('valid email');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('posts the credentials to /api/auth/register then /api/auth/login', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonBody({ status: 'created' }, 201))
      .mockResolvedValueOnce(jsonBody({ token: 'jwt-token' }, 200));
    render(<RegisterPage />);
    fillForm('ada@example.com', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /create account/i }));

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(fetchMock).toHaveBeenNthCalledWith(1, '/api/auth/register', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email: 'ada@example.com', password: 'correct horse battery' }),
    });
    expect(fetchMock).toHaveBeenNthCalledWith(2, '/api/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email: 'ada@example.com', password: 'correct horse battery' }),
    });
  });

  it('stores the token and routes to /leads when register+login succeed', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonBody({ status: 'created' }, 201))
      .mockResolvedValueOnce(jsonBody({ token: 'jwt-token' }, 200));
    render(<RegisterPage />);
    fillForm('ada@example.com', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /create account/i }));

    await waitFor(() => expect(pushMock).toHaveBeenCalledWith('/leads'));
    expect(getToken()).toBe('jwt-token');
  });

  it('shows the validation error on 422 and never routes', async () => {
    fetchMock.mockResolvedValueOnce(jsonBody({ error: 'invalid_request' }, 422));
    render(<RegisterPage />);
    fillForm('ada@example.com', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /create account/i }));

    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('valid email');
    expect(alert.textContent).toContain('8 characters');
    expect(getToken()).toBe('');
    expect(pushMock).not.toHaveBeenCalled();
  });

  it('shows a generic error when the account already exists and the login chain fails', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonBody({ status: 'created' }, 201)) // anti-enumeration duplicate answer
      .mockResolvedValueOnce(jsonBody({ error: 'invalid_credentials' }, 401));
    render(<RegisterPage />);
    fillForm('taken@example.com', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /create account/i }));

    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('already have an account');
    expect(getToken()).toBe('');
    expect(pushMock).not.toHaveBeenCalled();
  });

  it('shows the network error message when fetch rejects', async () => {
    fetchMock.mockRejectedValueOnce(new TypeError('network down'));
    render(<RegisterPage />);
    fillForm('ada@example.com', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /create account/i }));

    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Unable to sign up');
    expect(pushMock).not.toHaveBeenCalled();
  });

  it('disables the submit button while the request is pending', async () => {
    let resolveFetch!: (response: Response) => void;
    fetchMock.mockReturnValue(
      new Promise<Response>((resolve) => {
        resolveFetch = resolve;
      }),
    );
    render(<RegisterPage />);
    fillForm('ada@example.com', 'correct horse battery');

    fireEvent.click(screen.getByRole('button', { name: /create account/i }));

    const button = screen.getByRole('button', { name: /creating account/i }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);

    resolveFetch(jsonBody({ status: 'created' }, 201));
  });
});
