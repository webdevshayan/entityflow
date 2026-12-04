import type { Metadata } from 'next';
import Link from 'next/link';

import { ResolutionView } from '@/components/ResolutionView';

export const metadata: Metadata = {
  title: 'Duplicate Resolution — EntityFlow',
  description: 'Review, merge or dismiss AI-suggested duplicate clusters.',
};

/**
 * The duplicate-resolution surface (issue #42,
 * `entityflow_duplicate_resolution`): a focused task screen — breadcrumb task
 * header over the review content, no app chrome.
 */
export default function ResolvePage() {
  return (
    <div className="min-h-screen flex flex-col">
      <header className="h-[64px] bg-light-surface border-b border-light-outline px-lg flex items-center justify-between shrink-0">
        <div className="flex items-center gap-md">
          <Link
            href="/leads"
            className="inline-flex items-center gap-xs text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
          >
            <span className="material-symbols-outlined text-[18px]" aria-hidden="true">
              arrow_back
            </span>
            <span className="font-label text-label-lg">Leads</span>
          </Link>
          <span className="text-light-outline">/</span>
          <h1 className="font-title text-title-md text-light-on-surface">Duplicate Resolution</h1>
        </div>
      </header>

      <main className="flex-1 w-full max-w-5xl mx-auto p-xl flex flex-col gap-xl">
        <ResolutionView />
      </main>
    </div>
  );
}
