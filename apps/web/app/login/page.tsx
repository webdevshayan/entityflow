'use client';

import { useRouter } from 'next/navigation';
import { useState, type FormEvent } from 'react';

import { setToken } from '../../lib/auth';
import { ApiError, postJSON } from '../../lib/api';
import { EntityFlowMark } from '@/components/EntityFlowMark';

const invalidCredentials = 'Invalid email or password';
const networkError = 'Unable to sign in — please try again.';

/**
 * Login surface per the `entityflow_login` Stitch design (issue #42): a
 * 60/40 split screen — brand story, wireframe graphic and compliance footer
 * on the left, the credentials form on the right. All behavioral contracts
 * from the #3 chain are unchanged (POST /api/auth/login, sessionStorage
 * mirror, invalid-credentials alert, pending spinner).
 */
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
      const data = await postJSON<{ token?: string }>('/api/auth/login', { email, password });
      if (!data.token) {
        setError(invalidCredentials);
        return;
      }

      setToken(data.token);
      router.push('/leads');
    } catch (error) {
      setError(
        error instanceof ApiError && error.status === 401 ? invalidCredentials : networkError,
      );
    } finally {
      setPending(false);
    }
  }

  const fieldClasses =
    'h-[40px] w-full px-md rounded-sm bg-light-surface text-light-on-surface placeholder:text-light-on-surface-variant border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change';

  return (
    <main className="min-h-screen grid grid-cols-1 lg:grid-cols-[60%_40%]">
      {/* Left column (60%): brand, headline, wireframe graphic */}
      <section className="relative flex flex-col justify-between p-xl lg:p-2xl bg-light-background border-b lg:border-b-0 lg:border-r border-light-outline overflow-hidden">
        <header className="flex items-center gap-sm">
          <div className="w-8 h-8 rounded-sm bg-light-primary flex items-center justify-center">
            <EntityFlowMark size={18} />
          </div>
          <span className="font-title text-title-md text-light-on-background tracking-tight">
            EntityFlow
          </span>
        </header>

        <div className="my-2xl flex flex-col gap-xl max-w-xl">
          <div className="flex flex-col gap-md">
            <h1 className="font-display text-display-lg-mobile lg:text-display-lg text-light-on-background text-balance">
              Resolve your data. Close more deals.
            </h1>
            <p className="font-body text-body-md text-light-on-surface-variant text-pretty max-w-md">
              Enterprise entity resolution, automated deduplication, and natural-language pipeline
              intelligence built for revenue teams.
            </p>
          </div>

          <div className="w-full max-w-lg border border-light-outline rounded bg-light-surface p-lg">
            <svg
              viewBox="0 0 460 180"
              fill="none"
              className="w-full h-auto"
              aria-label="Abstract entity resolution wireframe diagram"
              role="img"
            >
              <line x1="0" y1="45" x2="460" y2="45" stroke="#E5E5E5" strokeWidth="1" />
              <line x1="0" y1="90" x2="460" y2="90" stroke="#E5E5E5" strokeWidth="1" />
              <line x1="0" y1="135" x2="460" y2="135" stroke="#E5E5E5" strokeWidth="1" />
              <line x1="115" y1="0" x2="115" y2="180" stroke="#E5E5E5" strokeWidth="1" />
              <line x1="230" y1="0" x2="230" y2="180" stroke="#E5E5E5" strokeWidth="1" />
              <line x1="345" y1="0" x2="345" y2="180" stroke="#E5E5E5" strokeWidth="1" />
              <rect x="24" y="26" width="96" height="36" rx="6" fill="#FFFFFF" stroke="#E5E5E5" />
              <rect x="36" y="38" width="48" height="4" rx="2" fill="#111111" />
              <rect x="36" y="48" width="68" height="3" rx="1.5" fill="#A3A3A3" />
              <rect x="24" y="118" width="96" height="36" rx="6" fill="#FFFFFF" stroke="#E5E5E5" />
              <rect x="36" y="130" width="40" height="4" rx="2" fill="#111111" />
              <rect x="36" y="140" width="64" height="3" rx="1.5" fill="#A3A3A3" />
              <path d="M120 44H176V90H202" stroke="#111111" strokeWidth="1.25" />
              <path d="M120 136H176V90H202" stroke="#111111" strokeWidth="1.25" />
              <path d="M258 90H330" stroke="#111111" strokeWidth="1.25" />
              <rect x="202" y="68" width="56" height="44" rx="6" fill="#000000" />
              <circle cx="230" cy="90" r="8" stroke="#FFFFFF" strokeWidth="1.5" />
              <path d="M226 90L229 93L235 87" stroke="#FFFFFF" strokeWidth="1.5" />
              <rect
                x="330"
                y="64"
                width="106"
                height="52"
                rx="6"
                fill="#FFFFFF"
                stroke="#111111"
                strokeWidth="1.25"
              />
              <rect x="344" y="78" width="56" height="4" rx="2" fill="#111111" />
              <rect x="344" y="88" width="76" height="3" rx="1.5" fill="#666666" />
              <rect x="344" y="98" width="38" height="6" rx="3" fill="#DCFCE7" />
            </svg>
          </div>
        </div>

        <footer className="flex items-center justify-between text-light-on-surface-variant">
          <span className="font-label text-label-md">EntityFlow Enterprise v2.4</span>
          <span className="font-label text-label-md">SOC2 Type II Certified</span>
        </footer>
      </section>

      {/* Right column (40%): login form */}
      <section className="flex items-center justify-center p-xl lg:p-2xl bg-light-surface">
        <div className="w-full max-w-[360px] flex flex-col gap-lg">
          <header className="flex flex-col gap-xs">
            <h2 className="font-headline text-headline-lg text-light-on-surface">
              Log in to EntityFlow
            </h2>
            <p className="font-body text-body-md text-light-on-surface-variant">
              Enter your workspace credentials to continue.
            </p>
          </header>

          <form onSubmit={handleSubmit} noValidate className="flex flex-col gap-md">
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Email</span>
              <input
                type="email"
                required
                placeholder="name@company.com"
                autoComplete="email"
                value={email}
                onChange={(event) => setEmail(event.target.value)}
                className={fieldClasses}
              />
            </label>

            <label className="flex flex-col gap-sm w-full">
              <span className="flex items-center justify-between">
                <span className="font-label text-label-md text-light-on-surface">Password</span>
                <a
                  href="#forgot-password"
                  className="font-label text-label-md text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
                >
                  Forgot password?
                </a>
              </span>
              <input
                type="password"
                required
                placeholder="••••••••••••"
                autoComplete="current-password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                className={fieldClasses}
              />
            </label>

            {error && (
              <p role="alert" className="font-body text-body-sm text-error">
                {error}
              </p>
            )}

            <button
              type="submit"
              disabled={pending}
              className="mt-sm inline-flex items-center justify-center w-full h-[40px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-lg hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-light-primary focus-visible:ring-offset-2 transition-opacity duration-state-change"
            >
              {pending ? <span role="status">Signing in…</span> : 'Log In'}
            </button>
          </form>

          <footer className="pt-md border-t border-light-outline text-center">
            <p className="font-body text-body-sm text-light-on-surface-variant">
              Don&apos;t have an account?
              <a href="#signup" className="font-label text-light-on-surface hover:underline ml-xs">
                Sign up
              </a>
            </p>
          </footer>
        </div>
      </section>
    </main>
  );
}
