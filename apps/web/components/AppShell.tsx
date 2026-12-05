'use client';

import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useEffect, useRef, useState, type ReactNode } from 'react';

import { clearToken } from '@/lib/auth';

import { EntityFlowMark } from '@/components/EntityFlowMark';
import { Icon } from '@/components/icons';

const navItem =
  'flex items-center gap-sm h-[36px] px-sm rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change';

/**
 * Application chrome per the `entityflow_leads_dashboard` Stitch design
 * (issue #42): the fixed 240px sidebar with the EntityFlow wordmark and
 * navigation, plus the 64px top bar. Search and page actions are slots the
 * page fills; the account menu is part of the shell and carries the LLM API
 * Keys entry point and Log Out. It closes on outside pointer-down or Escape,
 * and the trigger is a neutral Account control — the shell has no identity
 * data to show, so none is invented.
 */
export function AppShell({
  searchSlot,
  actionsSlot,
  children,
}: {
  searchSlot?: ReactNode;
  actionsSlot?: ReactNode;
  children: ReactNode;
}) {
  const router = useRouter();
  const [menuOpen, setMenuOpen] = useState(false);
  const menuRef = useRef<HTMLDivElement>(null);

  // Close the menu on outside pointer-down or Escape. The menu is generic
  // shell chrome — no hardcoded user persona behind it.
  useEffect(() => {
    if (!menuOpen) {
      return;
    }
    const onPointerDown = (event: MouseEvent | TouchEvent) => {
      if (menuRef.current && !menuRef.current.contains(event.target as Node)) {
        setMenuOpen(false);
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('touchstart', onPointerDown);
    // Key events bubble to window from any focused element, so the window
    // listener catches Escape wherever focus sits.
    window.addEventListener('keydown', onKeyDown);

    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('touchstart', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [menuOpen]);

  const logOut = () => {
    clearToken();
    router.push('/login');
  };

  return (
    <div className="min-h-screen flex">
      <aside className="w-[240px] shrink-0 min-h-screen bg-light-surface border-r border-light-outline flex flex-col justify-between p-md">
        <div className="flex flex-col gap-lg">
          <div className="flex items-center gap-sm px-sm py-xs">
            <div className="w-7 h-7 rounded-sm bg-light-primary flex items-center justify-center">
              <EntityFlowMark />
            </div>
            <span className="font-title text-title-md text-light-on-surface">EntityFlow</span>
          </div>

          <nav aria-label="Main navigation" className="flex flex-col gap-xs">
            <Link
              href="/leads"
              aria-current="page"
              className={`${navItem} bg-light-surface-container text-light-on-surface font-label`}
            >
              <Icon name="group" className="w-[18px] h-[18px]" />
              <span className="font-label text-label-lg">Leads</span>
            </Link>
            <Link href="/leads/upload" className={navItem}>
              <Icon name="upload_file" className="w-[18px] h-[18px]" />
              <span className="font-label text-label-lg">Upload</span>
            </Link>
            <Link href="/settings" className={navItem}>
              <Icon name="settings" className="w-[18px] h-[18px]" />
              <span className="font-label text-label-lg">Settings</span>
            </Link>
          </nav>
        </div>

        <div className="px-sm py-sm border-t border-light-outline">
          <span className="font-label text-label-md text-light-on-surface-variant">
            EntityFlow workspace
          </span>
        </div>
      </aside>

      <div className="flex-1 flex flex-col min-w-0">
        <header className="h-[64px] bg-light-surface border-b border-light-outline px-lg flex items-center justify-between gap-md">
          {searchSlot}
          <div className="flex items-center gap-md shrink-0">
            {actionsSlot}
            <div ref={menuRef} className="relative">
              <button
                type="button"
                aria-haspopup="true"
                aria-expanded={menuOpen}
                onClick={() => setMenuOpen((open) => !open)}
                className="flex items-center gap-sm h-[40px] px-sm rounded-sm border border-light-outline bg-light-surface hover:bg-light-surface-container transition-colors duration-state-change"
              >
                <Icon name="group" className="w-[16px] h-[16px] text-light-on-surface-variant" />
                <span className="font-label text-label-md text-light-on-surface hidden sm:inline">
                  Account
                </span>
                <Icon
                  name="expand_more"
                  className="w-[16px] h-[16px] text-light-on-surface-variant"
                />
              </button>
              {menuOpen && (
                <div className="absolute right-0 mt-sm w-48 bg-light-surface border border-light-outline rounded shadow-[0_4px_12px_rgba(0,0,0,0.08)] py-xs z-20">
                  <Link
                    href="/settings"
                    onClick={() => setMenuOpen(false)}
                    className="block px-md py-sm font-body text-body-sm text-light-on-surface hover:bg-light-surface-container"
                  >
                    LLM API Keys
                  </Link>
                  <div className="my-xs border-t border-light-outline" />
                  <button
                    type="button"
                    onClick={logOut}
                    className="block w-full text-left px-md py-sm font-body text-body-sm text-error hover:bg-light-surface-container"
                  >
                    Log Out
                  </button>
                </div>
              )}
            </div>
          </div>
        </header>

        {children}
      </div>
    </div>
  );
}
