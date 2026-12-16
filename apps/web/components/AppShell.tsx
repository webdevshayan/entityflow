'use client';

import Link from 'next/link';
import { usePathname, useRouter } from 'next/navigation';
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react';

import { clearToken } from '@/lib/auth';

import { EntityFlowMark } from '@/components/EntityFlowMark';
import { Icon, type IconName } from '@/components/icons';

const navItem =
  'flex items-center gap-sm h-[36px] px-sm rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change';
const navItemActive = `${navItem} bg-light-surface-container text-light-on-surface font-label`;

// Primary navigation, in display order. The single <nav> renders inside the
// sidebar, which collapses into an overlay drawer under md — one DOM node,
// so assistive tech and tests see exactly one navigation tree.
const NAV_ITEMS: Array<{ href: string; label: string; icon: IconName }> = [
  { href: '/leads', label: 'Leads', icon: 'group' },
  { href: '/companies', label: 'Companies', icon: 'folder' },
  { href: '/contacts', label: 'Contacts', icon: 'group' },
  { href: '/deals', label: 'Deals', icon: 'join_full' },
  { href: '/tasks', label: 'Tasks', icon: 'check_circle' },
  { href: '/agents', label: 'Agents', icon: 'support_agent' },
  { href: '/leads/upload', label: 'Upload', icon: 'upload_file' },
  { href: '/settings', label: 'Settings', icon: 'settings' },
];

// isActive resolves the one-true highlighted item: Upload wins on
// /leads/upload so it never bleeds into Leads, and every other destination
// highlights on itself plus its detail routes.
function isActive(pathname: string, href: string): boolean {
  if (href === '/leads') {
    return pathname === '/leads' || pathname.startsWith('/leads/');
  }
  if (href === '/leads/upload') {
    return false; // handled by the exact match below
  }

  return pathname === href || pathname.startsWith(`${href}/`);
}

const fieldClasses =
  'h-[40px] w-full px-md rounded-sm bg-light-background text-light-on-surface placeholder:text-light-on-surface-variant border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change';

/**
 * Application chrome per the `entityflow_leads_dashboard` Stitch design
 * (issue #42): the 240px sidebar with the EntityFlow wordmark and
 * navigation, plus the 64px top bar. Search and page actions are slots the
 * page fills; the account menu is part of the shell and carries the LLM API
 * Keys entry point and Log Out. It closes on outside pointer-down or Escape,
 * and the trigger is a neutral Account control — the shell has no identity
 * data to show, so none is invented.
 *
 * Responsive contract (mobile-first audit): under md the sidebar becomes an
 * overlay drawer toggled from a hamburger in the top bar (closes on
 * navigation, Escape, or backdrop tap), and the header carries a compact
 * global-search form that routes to /search — the drawer also links every
 * destination so nothing is unreachable at 360px.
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
  const [globalQuery, setGlobalQuery] = useState('');
  const menuRef = useRef<HTMLDivElement>(null);

  // Close the account menu on outside pointer-down. The menu is generic shell
  // chrome — no hardcoded user persona behind it.
  useEffect(() => {
    if (!menuOpen) {
      return;
    }
    const onPointerDown = (event: MouseEvent | TouchEvent) => {
      if (menuRef.current && !menuRef.current.contains(event.target as Node)) {
        setMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('touchstart', onPointerDown);

    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('touchstart', onPointerDown);
    };
  }, [menuOpen]);

  // Escape closes whichever overlay is open — the account menu or the mobile
  // drawer — independently of each other's state. Key events bubble to window
  // from any focused element, so the window listener catches Escape wherever
  // focus sits. The drawer's Escape path previously sat inside the menu-gated
  // effect, so Escape never closed the drawer while the menu was closed
  // (responsive deep-audit, issue #62).
  useEffect(() => {
    if (!menuOpen && !drawerOpen) {
      return;
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setMenuOpen(false);
        setDrawerOpen(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);

    return () => window.removeEventListener('keydown', onKeyDown);
  }, [menuOpen, drawerOpen]);

  // Navigating closes the mobile drawer so content is never buried.
  useEffect(() => {
    setDrawerOpen(false);
  }, [pathname]);

  const logOut = () => {
    clearToken();
    router.push('/login');
  };

  const submitGlobalSearch = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const query = globalQuery.trim();
    if (!query) {
      return;
    }
    router.push(`/search?q=${encodeURIComponent(query)}`);
  };

  return (
    <div className="min-h-screen flex">
      {/* Backdrop for the mobile drawer; inert on md+ via CSS. */}
      {drawerOpen && (
        <button
          type="button"
          aria-label="Close navigation menu"
          onClick={() => setDrawerOpen(false)}
          className="fixed inset-0 z-40 bg-black/30 md:hidden"
        />
      )}

      <aside
        id="app-sidebar"
        aria-label="Sidebar"
        className={`fixed inset-y-0 left-0 z-50 w-[260px] shrink-0 bg-light-surface border-r border-light-outline flex flex-col justify-between p-md overflow-y-auto transition-transform duration-surface-enter md:static md:translate-x-0 md:z-auto ${
          drawerOpen ? 'translate-x-0' : '-translate-x-full'
        }`}
      >
        <div className="flex flex-col gap-lg">
          <div className="flex items-center justify-between gap-sm px-sm py-xs">
            <Link href="/leads" className="flex items-center gap-sm">
              <div className="w-7 h-7 rounded-sm bg-light-primary flex items-center justify-center">
                <EntityFlowMark />
              </div>
              <span className="font-title text-title-md text-light-on-surface">EntityFlow</span>
            </Link>
            <button
              type="button"
              aria-label="Close navigation menu"
              onClick={() => setDrawerOpen(false)}
              className="md:hidden inline-flex items-center justify-center w-8 h-8 rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
            >
              <Icon name="close" className="w-[18px] h-[18px]" />
            </button>
          </div>

          <nav aria-label="Main navigation" className="flex flex-col gap-xs">
            {NAV_ITEMS.map((item) => {
              const active = isActive(pathname, item.href) || pathname === item.href;

              return (
                <Link
                  key={item.href}
                  href={item.href}
                  aria-current={active ? 'page' : undefined}
                  className={active ? navItemActive : navItem}
                >
                  <Icon name={item.icon} className="w-[18px] h-[18px]" />
                  <span className="font-label text-label-lg">{item.label}</span>
                </Link>
              );
            })}
          </nav>
        </div>

        <div className="px-sm py-sm border-t border-light-outline">
          <span className="font-label text-label-md text-light-on-surface-variant">
            EntityFlow workspace
          </span>
        </div>
      </aside>

      <div className="flex-1 flex flex-col min-w-0">
        <header className="h-[64px] bg-light-surface border-b border-light-outline px-md lg:px-lg flex items-center justify-between gap-md">
          <div className="flex items-center gap-md flex-1 min-w-0">
            <button
              type="button"
              aria-label="Open navigation menu"
              aria-controls="app-sidebar"
              aria-expanded={drawerOpen}
              onClick={() => setDrawerOpen(true)}
              className="md:hidden inline-flex items-center justify-center w-[40px] h-[40px] shrink-0 rounded-sm border border-light-outline bg-light-surface text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
            >
              <Icon name="menu" className="w-[18px] h-[18px]" />
            </button>
            <form
              onSubmit={submitGlobalSearch}
              className="relative hidden md:flex items-center w-full max-w-[220px]"
            >
              <span className="sr-only">Search everything</span>
              <Icon
                name="search"
                className="w-[18px] h-[18px] text-light-on-surface-variant absolute left-md pointer-events-none"
              />
              <input
                type="search"
                aria-label="Search everything"
                placeholder="Search everything..."
                value={globalQuery}
                onChange={(event) => setGlobalQuery(event.target.value)}
                className={`${fieldClasses} pl-[40px]`}
              />
            </form>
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
    </div>
  );
}
