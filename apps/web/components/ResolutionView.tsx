'use client';

// Review surface for the resolve pipeline's suggestions (issue #10): shows
// duplicate groups with confidence badges and their member leads. Merging
// and dismissing are explicit user actions only — there is no auto-merge
// path anywhere in this component.
import { useEffect, useState } from 'react';

import { dismissSuggestion, fetchSuggestions, mergeSuggestion } from '../lib/resolve';
import type { Suggestion } from '../lib/resolve';

// Groups below this confidence render with the warning marker.
const LOW_CONFIDENCE = 0.5;

function confidenceLabel(confidence: number): string {
  return `${Math.round(confidence * 100)}%`;
}

function badgeClassName(confidence: number): string {
  return confidence < LOW_CONFIDENCE
    ? 'confidence-badge confidence-badge-warning'
    : 'confidence-badge';
}

function badgeAriaLabel(confidence: number): string {
  return confidence < LOW_CONFIDENCE
    ? `low confidence ${confidenceLabel(confidence)}`
    : `confidence ${confidenceLabel(confidence)}`;
}

export default function ResolutionView() {
  const [suggestions, setSuggestions] = useState<Suggestion[]>([]);
  const [error, setError] = useState('');
  // Separate from the load error: an action failure must NOT replace the
  // list — the failed group stays visible so success is never implied
  // (PR #29 review fix).
  const [actionError, setActionError] = useState('');

  useEffect(() => {
    let cancelled = false;
    fetchSuggestions()
      .then((items) => {
        if (!cancelled) {
          setSuggestions(items);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setError('Could not load resolution suggestions.');
        }
      });

    return () => {
      cancelled = true;
    };
  }, []);

  const removeGroup = (id: string) => {
    setSuggestions((current) => current.filter((item) => item.id !== id));
  };

  // A failed merge/dismiss keeps the group on screen and surfaces a visible
  // alert — the void-discarded rejection used to vanish silently.
  const handleMerge = async (id: string) => {
    try {
      await mergeSuggestion(id);
    } catch {
      setActionError('Merge failed — the group is unchanged. Try again.');
      return;
    }
    setActionError('');
    removeGroup(id);
  };

  const handleDismiss = async (id: string) => {
    try {
      await dismissSuggestion(id);
    } catch {
      setActionError('Dismiss failed — the group is unchanged. Try again.');
      return;
    }
    setActionError('');
    removeGroup(id);
  };

  if (error !== '') {
    return <p role="alert">{error} Check your LLM API key in Settings.</p>;
  }

  return (
    <section>
      <h2>Resolution suggestions</h2>
      {actionError !== '' ? <p role="alert">{actionError}</p> : null}
      <ul>
        {suggestions.map((suggestion) => (
          <li key={suggestion.id} aria-label={`Suggestion: ${suggestion.name}`}>
            <h3>{suggestion.name}</h3>
            <span
              className={badgeClassName(suggestion.confidence)}
              aria-label={badgeAriaLabel(suggestion.confidence)}
            >
              {confidenceLabel(suggestion.confidence)}
            </span>
            <ul>
              {suggestion.leads.map((lead) => (
                <li key={lead.id}>{lead.name}</li>
              ))}
            </ul>
            <p>
              <button type="button" onClick={() => void handleMerge(suggestion.id)}>
                Merge
              </button>{' '}
              <button type="button" onClick={() => void handleDismiss(suggestion.id)}>
                Dismiss
              </button>
            </p>
          </li>
        ))}
      </ul>
    </section>
  );
}
