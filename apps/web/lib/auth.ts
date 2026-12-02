// In-memory session token store. The issue's DoD forbids localStorage, so the
// token lives in module state: it survives route changes within a session and
// clears on reload. Any persisted strategy is issue #13's call.
let token = '';

export function setToken(value: string): void {
  token = value;
}

export function getToken(): string {
  return token;
}

export function clearToken(): void {
  token = '';
}
