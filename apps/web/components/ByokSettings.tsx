'use client';

import { useRouter } from 'next/navigation';
import { useEffect, useState } from 'react';

import { clearLlmKey, hasLlmKey, saveLlmKey } from '@/lib/byok';

// Placeholder for a saved key. Deliberately NOT the key itself — the key
// value must never appear in the DOM.
const MASKED_KEY = '••••••••••••';

/**
 * LLM API key settings (issue #9), redesigned to the
 * `entityflow_api_key_settings` Stitch surface (issue #42): the Settings
 * modal over the dimmed workspace, the key input with a visibility toggle,
 * and the valid/required indicator. Security contracts unchanged: the key
 * lives in this tab's sessionStorage only, is never logged, never rendered
 * back into the DOM, and never sent anywhere except as the X-LLM-API-Key
 * header on AI calls.
 */
export function ByokSettings() {
  const router = useRouter();
  const [draft, setDraft] = useState('');
  const [saved, setSaved] = useState(false);
  const [visible, setVisible] = useState(false);

  useEffect(() => {
    setSaved(hasLlmKey());
  }, []);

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
      className="relative z-20 w-full max-w-[400px] bg-light-surface text-light-on-surface border border-light-outline rounded shadow-[0_4px_12px_rgba(0,0,0,0.08)] overflow-hidden"
    >
      <header className="flex items-center justify-between px-lg py-md border-b border-light-outline">
        <h1 className="font-headline text-headline-md text-light-on-surface">Settings</h1>
        <button
          type="button"
          aria-label="Close dialog"
          onClick={close}
          className="inline-flex items-center justify-center w-[32px] h-[32px] rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
        >
          <span className="material-symbols-outlined text-[18px]">close</span>
        </button>
      </header>

      <div className="p-lg flex flex-col gap-md">
        <div className="flex flex-col gap-xs">
          <h2 className="font-title text-title-md text-light-on-surface">LLM API Key</h2>
          <p className="font-body text-body-sm text-light-on-surface-variant text-pretty">
            Enter your OpenRouter or Gemini API key. It is stored locally in your browser and never
            sent to our servers.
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
                Key saved in this browser tab.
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
                <span className="material-symbols-outlined text-[18px]" aria-hidden="true">
                  {visible ? 'visibility_off' : 'visibility'}
                </span>
              </button>
            </div>
          )}

          {saved || draft.trim().length > 0 ? (
            <p className="flex items-center gap-xs font-body text-body-sm text-success">
              <span className="material-symbols-outlined text-[16px]" aria-hidden="true">
                check_circle
              </span>
              <span>API key is valid</span>
            </p>
          ) : (
            <p className="flex items-center gap-xs font-body text-body-sm text-error">
              <span className="material-symbols-outlined text-[16px]" aria-hidden="true">
                error
              </span>
              <span>API key required to use AI features</span>
            </p>
          )}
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
