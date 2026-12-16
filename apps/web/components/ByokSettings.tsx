'use client';

import { useRouter } from 'next/navigation';
import { useEffect, useState } from 'react';

import { clearLlmKey, hasLlmKey, saveLlmKey, getLlmModel, saveLlmModel } from '@/lib/byok';
import { fetchFreeModels, type FreeModel } from '@/lib/ai';
import { Icon } from '@/components/icons';

// Placeholder for a saved key. Deliberately NOT the key itself — the key
// value must never appear in the DOM.
const MASKED_KEY = '••••••••••••';

// The #9 DoD requires copy that states plainly where the key lives and when
// it is deleted — kept in one place so the promise and the behavior stay
// glued together (restored verbatim from the pre-#42 component).
const STORAGE_POLICY_COPY =
  "Your key is stored only in this browser tab's sessionStorage — never on our servers — and is attached to AI requests as the X-LLM-API-Key header. Remove key deletes it immediately; closing this tab also erases it.";

/**
 * LLM API key settings (issue #9), redesigned to the
 * `entityflow_api_key_settings` Stitch surface (issue #42): the Settings
 * modal over the dimmed workspace, the key input with a visibility toggle,
 * and the saved/required indicator. Security contracts unchanged: the key
 * lives in this tab's sessionStorage only, is never logged, never rendered
 * back into the DOM, and never sent anywhere except as the X-LLM-API-Key
 * header on AI calls.
 *
 * The storage-policy copy below is the #9 DoD requirement that glues the
 * promise to the behavior — it states where the key lives and exactly when
 * it is deleted, so it must not be shortened to "stored locally".
 *
 * The indicator is deliberately honest about validity: the key is never
 * validated client-side (#9 forbids fetch-on-save), so a saved key reads
 * "Key saved" — never "valid" — and the required hint stays until Save.
 */
export function ByokSettings() {
  const router = useRouter();
  const [draft, setDraft] = useState('');
  const [saved, setSaved] = useState(false);
  const [visible, setVisible] = useState(false);

  useEffect(() => {
    setSaved(hasLlmKey());
  }, []);

  // Free-model selector state (issue #70): the catalog arrives from
  // GET /api/ai/models (free chat models only — the selector cannot offer a
  // paid option), the pick persists in sessionStorage next to the key and
  // rides the body of every AI request.
  const [models, setModels] = useState<FreeModel[]>([]);
  const [defaultModel, setDefaultModel] = useState('openrouter/free');
  const [pickedModel, setPickedModel] = useState('');
  const [modelsFailed, setModelsFailed] = useState(false);
  // The catalog loads lazily — on the first interaction with the selector,
  // never on mount: the settings surface keeps its zero-fetch-on-mount
  // privacy contract (#9/#42), and the public listing costs nothing until
  // the user actually looks at it.
  const [modelsLoaded, setModelsLoaded] = useState(false);

  useEffect(() => {
    setSaved(hasLlmKey());
    setPickedModel(getLlmModel() ?? '');
  }, []);

  const loadModels = () => {
    if (modelsLoaded) {
      return;
    }
    setModelsLoaded(true);
    fetchFreeModels()
      .then((catalog) => {
        setModels(catalog.models);
        setDefaultModel(catalog.default);
      })
      .catch(() => setModelsFailed(true));
  };

  const handlePickModel = (model: string) => {
    setPickedModel(model);
    if (model === '') {
      // Empty pick = route default: clear the stored override.
      sessionStorage.removeItem('ef.llm.model');
      return;
    }
    saveLlmModel(model);
  };

  const handleSave = () => {
    if (draft.trim() === '') {
      return;
    }
    saveLlmKey(draft.trim());
    setDraft('');
    setSaved(true);
  };

  const handleRemove = () => {
    clearLlmKey();
    setSaved(false);
  };

  const close = () => {
    router.push('/leads');
  };

  return (
    <section
      role="dialog"
      aria-modal="true"
      aria-label="LLM API key settings"
      className="relative z-20 w-full sm:max-w-[400px] max-h-[85vh] overflow-y-auto bg-light-surface text-light-on-surface border border-light-outline rounded-t sm:rounded shadow-[0_4px_12px_rgba(0,0,0,0.08)]"
    >
      <header className="flex items-center justify-between px-lg py-md border-b border-light-outline">
        <h1 className="font-headline text-headline-md text-light-on-surface">Settings</h1>
        <button
          type="button"
          aria-label="Close dialog"
          onClick={close}
          className="inline-flex items-center justify-center w-[32px] h-[32px] rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
        >
          <Icon name="close" className="w-[18px] h-[18px]" />
        </button>
      </header>

      <div className="p-lg flex flex-col gap-md">
        <div className="flex flex-col gap-xs">
          <h2 className="font-title text-title-md text-light-on-surface">LLM API Key</h2>
          <p className="font-body text-body-sm text-light-on-surface-variant text-pretty">
            Enter your OpenRouter or Gemini API key.
          </p>
          <p className="font-body text-body-sm text-light-on-surface-variant text-pretty">
            {STORAGE_POLICY_COPY}
          </p>
        </div>

        <div className="flex flex-col gap-sm">
          <label htmlFor="api-key-input" className="font-label text-label-md text-light-on-surface">
            API Key
          </label>
          {saved ? (
            <div className="flex flex-col gap-sm">
              <p
                className="font-body text-body-md text-light-on-surface"
                aria-label="Masked saved key"
              >
                <span aria-hidden="true">{MASKED_KEY}</span>
              </p>
              <p className="font-body text-body-sm text-light-on-surface-variant">
                Stored in this browser tab&apos;s sessionStorage.
              </p>
            </div>
          ) : (
            <div className="relative flex items-center">
              <input
                id="api-key-input"
                type={visible ? 'text' : 'password'}
                value={draft}
                onChange={(event) => setDraft(event.target.value)}
                placeholder="sk-or-v1-... or AIza..."
                autoComplete="off"
                className="h-[40px] w-full pl-md pr-[40px] rounded-sm bg-light-surface text-light-on-surface placeholder:text-light-on-surface-variant border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change"
              />
              <button
                type="button"
                aria-label="Toggle API key visibility"
                onClick={() => setVisible((state) => !state)}
                className="absolute right-sm inline-flex items-center justify-center w-[32px] h-[32px] rounded-sm text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
              >
                <Icon
                  name={visible ? 'visibility_off' : 'visibility'}
                  className="w-[18px] h-[18px]"
                />
              </button>
            </div>
          )}

          {saved ? (
            <p className="flex items-center gap-xs font-body text-body-sm text-success">
              <Icon name="check_circle" className="w-[16px] h-[16px]" />
              <span>Key saved</span>
            </p>
          ) : (
            <p className="flex items-center gap-xs font-body text-body-sm text-error">
              <Icon name="error" className="w-[16px] h-[16px]" />
              <span>API key required to use AI features</span>
            </p>
          )}
        </div>

        <div className="flex flex-col gap-sm border-t border-light-outline pt-md">
          <label htmlFor="model-select" className="font-label text-label-md text-light-on-surface">
            AI Model
          </label>
          {modelsFailed ? (
            <p className="font-body text-body-sm text-light-on-surface-variant">
              Model list unavailable right now — the free default (openrouter/free) is used.
            </p>
          ) : (
            <select
              id="model-select"
              value={pickedModel}
              onFocus={loadModels}
              onPointerDown={loadModels}
              onChange={(event) => handlePickModel(event.target.value)}
              className="h-[40px] w-full px-md rounded-sm bg-light-surface text-light-on-surface border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary transition-colors duration-state-change"
            >
              <option value="">
                {defaultModel} (default)
              </option>
              {models.map((model) => (
                <option key={model.id} value={model.id}>
                  {model.name} — {Math.round(model.context_length / 1000)}k ctx
                </option>
              ))}
            </select>
          )}
          <p className="font-body text-body-sm text-light-on-surface-variant">
            Free models only — the selector lists zero-cost chat models fetched live from the gateway, and a paid pick is rejected by the backend.
          </p>
        </div>
      </div>

      <footer className="flex items-center justify-between gap-sm px-lg py-md border-t border-light-outline bg-light-background">
        {saved ? (
          <button
            type="button"
            onClick={handleRemove}
            className="inline-flex items-center justify-center h-[40px] px-md rounded-sm bg-transparent font-label text-label-lg text-error hover:bg-light-surface-container transition-colors duration-state-change"
          >
            Remove key
          </button>
        ) : (
          <span />
        )}
        <div className="flex items-center gap-sm">
          <button
            type="button"
            onClick={close}
            className="inline-flex items-center justify-center h-[40px] px-md rounded-sm bg-transparent text-light-on-surface-variant font-label text-label-lg hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
          >
            Cancel
          </button>
          {!saved && (
            <button
              type="button"
              onClick={handleSave}
              className="inline-flex items-center justify-center h-[40px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-lg hover:opacity-90 transition-opacity duration-state-change"
            >
              Save Key
            </button>
          )}
        </div>
      </footer>
    </section>
  );
}
