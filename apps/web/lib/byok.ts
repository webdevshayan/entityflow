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

// Model selection storage (issue #70). The picked free model rides with the
// key's posture: sessionStorage, dies with the tab, never a cookie. An empty
// pick means "route default" — the OpenRouter free auto-router.
export const MODEL_STORAGE_KEY = 'ef.llm.model';

export function saveLlmModel(model: string): void {
  sessionStorage.setItem(MODEL_STORAGE_KEY, model);
}

export function getLlmModel(): string | null {
  return sessionStorage.getItem(MODEL_STORAGE_KEY);
}

export function clearLlmModel(): void {
  sessionStorage.removeItem(MODEL_STORAGE_KEY);
}
