import { JWT_STORAGE_KEY } from './leads';

// Session token store with a tab-scoped mirror. The issue's DoD forbids
// localStorage; sessionStorage clears with the tab, so it is the persistence
// layer of record. The in-memory value stays the fast path, and the mirror is
// the contract main-side consumers read (tenantAuthHeaders in lib/leads.ts
// reads JWT_STORAGE_KEY directly) — one token, no second source of truth.
let token = '';

export function setToken(value: string): void {
  token = value;
  if (typeof window === 'undefined') return;
  if (value) {
    window.sessionStorage.setItem(JWT_STORAGE_KEY, value);
  } else {
    window.sessionStorage.removeItem(JWT_STORAGE_KEY);
  }
}

export function getToken(): string {
  if (!token && typeof window !== 'undefined') {
    token = window.sessionStorage.getItem(JWT_STORAGE_KEY) ?? '';
  }
  return token;
}

export function clearToken(): void {
  setToken('');
}
