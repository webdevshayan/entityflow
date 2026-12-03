// BYOK storage helpers (issue #9). The user's LLM key lives in sessionStorage
// only: it dies with the tab, and never touches localStorage, cookies or the
// network for persistence. It reaches the backend exclusively as the
// X-LLM-API-Key header on AI requests (see lib/ai.ts).
export const BYOK_STORAGE_KEY = 'ef.llm.key';

export function saveLlmKey(key: string): void {
  sessionStorage.setItem(BYOK_STORAGE_KEY, key);
}

export function getLlmKey(): string | null {
  return sessionStorage.getItem(BYOK_STORAGE_KEY);
}

export function clearLlmKey(): void {
  sessionStorage.removeItem(BYOK_STORAGE_KEY);
}

export function hasLlmKey(): boolean {
  return getLlmKey() !== null;
}
