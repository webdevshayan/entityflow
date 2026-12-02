'use client';

import { useRouter } from 'next/navigation';
import { useState, type FormEvent } from 'react';

import { setToken } from '../../lib/auth';

const invalidCredentials = 'Invalid email or password';
const networkError = 'Unable to sign in — please try again.';

export default function LoginPage() {
  const router = useRouter();
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!email.trim() || !password) {
      return;
    }

    setPending(true);
    setError('');
    try {
      const response = await fetch('/api/auth/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email, password }),
      });
      if (!response.ok) {
        setError(invalidCredentials);
        return;
      }

      const data = (await response.json()) as { token?: string };
      if (!data.token) {
        setError(invalidCredentials);
        return;
      }

      setToken(data.token);
      router.push('/leads');
    } catch {
      setError(networkError);
    } finally {
      setPending(false);
    }
  }

  return (
    <main>
      <h1>Sign in to EntityFlow</h1>
      {error && <p role="alert">{error}</p>}
      <form onSubmit={handleSubmit} noValidate>
        <label htmlFor="email">Email</label>
        <input
          id="email"
          name="email"
          type="email"
          autoComplete="email"
          value={email}
          onChange={(event) => setEmail(event.target.value)}
        />
        <label htmlFor="password">Password</label>
        <input
          id="password"
          name="password"
          type="password"
          autoComplete="current-password"
          value={password}
          onChange={(event) => setPassword(event.target.value)}
        />
        <button type="submit" disabled={pending}>
          {pending ? <span role="status">Signing in…</span> : 'Sign in'}
        </button>
      </form>
    </main>
  );
}
