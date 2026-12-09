'use client';

import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { usePathname } from 'next/navigation';

import { clearToken } from '@/lib/auth';

import { EntityFlowMark } from '@/components/EntityFlowMark';
import { Icon } from '@/components/icons';

const navItem =
  'flex items-center gap-sm h-[36px] px-sm rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change';

const navItemActive = `${navItem} bg-light-surface-container text-light-on-surface font-label`;

/**
 * The CRM navigation (Day-3 flagship): leads stay first, the new surfaces
 * follow, and the active item is derived from the URL rather than hardcoded
 * so every page renders the same shell with its own section highlighted.
 */
const NAV_ITEMS: Array<{
  href: string;
  label: string;
  icon:
    | 'group'
    | 'upload_file'
    | 'folder'
    | 'join_full'
    | 'check_circle'
    | 'support_agent'
    | 'settings';
}> = [
  { href: '/leads', label: 'Leads', icon: 'group' },
  { href: '/leads/upload', label: 'Upload', icon: 'upload_file' },
  { href: '/companies', label: 'Companies', icon: 'folder' },
  { href: '/contacts', label: 'Contacts', icon: 'group' },
  { href: '/deals', label: 'Deals', icon: 'join_full' },
  { href: '/tasks', label: 'Tasks', icon: 'check_circle' },
  { href: '/agents', label: 'Agents', icon: 'support_agent' },
  { href: '/settings', label: 'Settings', icon: 'settings' },
];

/**
 * Application chrome per the `entityflow_leads_dashboard` Stitch design
 * (issue #42): the fixed 240px sidebar with the EntityFlow wordmark and
 * navigation, plus the 64px top bar. Search and page actions are slots the
 * page fills; the account menu is part of the shell and carries the LLM API
 * Keys entry point and Log Out. It closes on outside pointer-down or Escape,
 * and the trigger is a neutral Account control — the shell has no identity
 * data to show, so none is invented.
 *
 * Responsive (Day-3 UI audit): the sidebar is desktop-only; below the lg
 * breakpoint it collapses into a drawer the header's menu button toggles,
 * so no page ever scrolls horizontally to reach navigation at 360px.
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
  const pathname = usePathname();
  const [menuOpen, setMenuOpen] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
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

  // The drawer closes on Escape, and any navigation closes it — a drawer
  // that survives its own link click traps mobile users on a dim overlay.
  useEffect(() => {
    if (!drawerOpen) {
      return;
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setDrawerOpen(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);

    return () => {
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [drawerOpen]);

  useEffect(() => {
    setDrawerOpen(false);
  }, [pathname]);

  const logOut = () => {
    clearToken();
    router.push('/login');
  };

  const navLinks = (onNavigate?: () => void) =>
    NAV_ITEMS.map((item) => {
      const active =
        pathname === item.href || (item.href !== '/' && pathname.startsWith(`${item.href}/`));

      return (
        <Link
          key={item.href}
          href={item.href}
          aria-current={active ? 'page' : undefined}
          onClick={onNavigate}
          className={active ? navItemActive : navItem}
        >
          <Icon name={item.icon} className="w-[18px] h-[18px]" />
          <span className="font-label text-label-lg">{item.label}</span>
        </Link>
      );
    });

  return (
    <div className="min-h-screen flex">
      <aside className="hidden lg:flex w-[240px] shrink-0 min-h-screen bg-light-surface border-r border-light-outline flex-col justify-between p-md">
        <div className="flex flex-col gap-lg">
          <div className="flex items-center gap-sm px-sm py-xs">
            <div className="w-7 h-7 rounded-sm bg-light-primary flex items-center justify-center">
              <EntityFlowMark />
            </div>
            <span className="font-title text-title-md text-light-on-surface">EntityFlow</span>
          </div>

          <nav aria-label="Main navigation" className="flex flex-col gap-xs">
            {navLinks()}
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
          <div className="flex items-center gap-md min-w-0 flex-1">
            <button
              type="button"
              aria-label="Open navigation menu"
              aria-expanded={drawerOpen}
              onClick={() => setDrawerOpen(true)}
              className="lg:hidden inline-flex flex-col items-center justify-center gap-[3px] w-[40px] h-[40px] rounded-sm border border-light-outline bg-light-surface text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
            >
              <span aria-hidden="true" className="block w-[16px] h-[2px] bg-current rounded" />
              <span aria-hidden="true" className="block w-[16px] h-[2px] bg-current rounded" />
              <span aria-hidden="true" className="block w-[16px] h-[2px] bg-current rounded" />
            </button>
            {searchSlot}
          </div>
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

      {drawerOpen && (
        <div className="lg:hidden fixed inset-0 z-40">
          <div
            aria-hidden="true"
            className="absolute inset-0 bg-light-primary/50"
            onClick={() => setDrawerOpen(false)}
          />
          <aside
            role="dialog"
            aria-modal="true"
            aria-label="Navigation menu"
            className="absolute left-0 top-0 bottom-0 w-[240px] max-w-[80vw] bg-light-surface border-r border-light-outline flex flex-col justify-between p-md"
          >
            <div className="flex flex-col gap-lg">
              <div className="flex items-center justify-between px-sm py-xs">
                <div className="flex items-center gap-sm">
                  <div className="w-7 h-7 rounded-sm bg-light-primary flex items-center justify-center">
                    <EntityFlowMark />
                  </div>
                  <span className="font-title text-title-md text-light-on-surface">EntityFlow</span>
                </div>
                <button
                  type="button"
                  aria-label="Close navigation menu"
                  onClick={() => setDrawerOpen(false)}
                  className="inline-flex items-center justify-center w-[32px] h-[32px] rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
                >
                  <Icon name="close" className="w-[18px] h-[18px]" />
                </button>
              </div>
              <nav aria-label="Main navigation" className="flex flex-col gap-xs">
                {navLinks(() => setDrawerOpen(false))}
              </nav>
            </div>
            <div className="px-sm py-sm border-t border-light-outline">
              <span className="font-label text-label-md text-light-on-surface-variant">
                EntityFlow workspace
              </span>
            </div>
          </aside>
        </div>
      )}
    </div>
  );
}
