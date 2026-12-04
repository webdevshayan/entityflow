'use client';

// Settings modal for the user's own LLM key (issue #9). The key is stored
// only in this browser tab's sessionStorage (see lib/byok.ts): it is never
// logged, never rendered back into the DOM, never sent anywhere except as
// the X-LLM-API-Key header on AI calls, and is deleted by "Remove key" or
// when the tab closes.
import { useEffect, useState } from 'react';

import { clearLlmKey, hasLlmKey, saveLlmKey } from '../lib/byok';

// Placeholder for a saved key. Deliberately NOT the key itself — the key
// value must never appear in the DOM.
const MASKED_KEY = '••••••••••••';

// The DoD requires copy that states plainly where the key lives and when it
// is deleted — kept in one place so the promise and the behavior stay glued.
const STORAGE_POLICY_COPY =
  "Your key is stored only in this browser tab's sessionStorage — never on our servers — and is attached to AI requests as the X-LLM-API-Key header. Remove key deletes it immediately; closing this tab also erases it.";

export default function ByokSettings() {
  const [open, setOpen] = useState(false);
  const [saved, setSaved] = useState(false);
  const [draft, setDraft] = useState('');

  useEffect(() => {
    // sessionStorage survives reloads within the tab; reflect it on mount.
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

  if (!open) {
    return (
      <p>
        <button type="button" onClick={() => setOpen(true)}>
          Settings
        </button>
      </p>
    );
  }

  return (
    <section role="dialog" aria-label="LLM API key settings">
      <h2>LLM API key</h2>
      {saved ? (
        <p>
          <span aria-hidden="true">{MASKED_KEY}</span> Key saved in this browser tab.
        </p>
      ) : (
        <p>
          <label htmlFor="llm-api-key">LLM API key</label>
          <br />
          <input
            id="llm-api-key"
            type="password"
            autoComplete="off"
            value={draft}
            onChange={(event) => setDraft(event.target.value)}
          />
        </p>
      )}
      <p>{STORAGE_POLICY_COPY}</p>
      <p>
        {saved ? (
          <button type="button" onClick={handleRemove}>
            Remove key
          </button>
        ) : (
          <button type="button" onClick={handleSave}>
            Save key
          </button>
        )}{' '}
        <button type="button" onClick={() => setOpen(false)}>
          Close
        </button>
      </p>
    </section>
  );
}
