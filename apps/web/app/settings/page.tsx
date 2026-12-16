import type { Metadata } from 'next';

import { ByokSettings } from '@/components/ByokSettings';

export const metadata: Metadata = {
  title: 'Settings — EntityFlow',
  description: 'Your LLM API key, stored only in this browser.',
};

/**
 * The settings surface (issue #42, `entityflow_api_key_settings`): the
 * Settings modal over the dimmed workspace shell. Reached from the avatar
 * menu or the sidebar's Settings item. Responsive contract (issue #62):
 * below 640px the dialog docks to the bottom edge as a full-bleed sheet and
 * centers from 640px up.
 */
export default function SettingsPage() {
  return (
    <div className="min-h-screen relative flex items-end sm:items-center justify-center sm:p-lg">
      {/* Muted workspace shell behind the overlay, per the design */}
      <div
        aria-hidden="true"
        className="fixed inset-0 flex pointer-events-none select-none opacity-40"
      >
        <aside className="w-[240px] bg-light-surface border-r border-light-outline p-md flex flex-col gap-md">
          <div className="h-7 w-28 bg-light-surface-container rounded-sm" />
          <div className="h-8 w-full bg-light-surface-container rounded-sm" />
          <div className="h-8 w-full bg-light-surface-container rounded-sm" />
          <div className="h-8 w-full bg-light-surface-container rounded-sm" />
        </aside>
        <div className="flex-1 p-xl flex flex-col gap-lg">
          <div className="h-8 w-48 bg-light-surface-container rounded-sm" />
          <div className="h-64 w-full bg-light-surface border border-light-outline rounded" />
        </div>
      </div>

      {/* Solid semi-transparent overlay, no blur */}
      <div aria-hidden="true" className="fixed inset-0 bg-light-primary/50 z-10" />

      <ByokSettings />
    </div>
  );
}
