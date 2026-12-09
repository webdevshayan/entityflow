'use client';

import Link from 'next/link';

import { formatMoney, type SearchResults } from '@/lib/crm';

import { CrmEmpty } from '@/components/crm/states';

/**
 * Global search results: the grouped fan-out from GET /api/search rendered
 * as per-type sections. Rows deep-link to the detail pages; a zero-hit
 * query renders the honest "nothing matched" state.
 */
export function SearchResultsView({
  query,
  results,
  total,
}: {
  query: string;
  results: SearchResults;
  total: number;
}) {
  if (total === 0) {
    return (
      <CrmEmpty
        message={`Nothing matched “${query}”.`}
        hint="Search covers leads, companies, contacts, deals, and tasks."
      />
    );
  }

  return (
    <div className="flex flex-col gap-lg">
      <p
        className="font-body text-body-sm text-light-on-surface-variant tabular-nums"
        role="status"
      >
        {total} result{total === 1 ? '' : 's'} for “{query}”
      </p>

      {results.companies.length > 0 && (
        <Group heading={`Companies (${results.companies.length})`}>
          {results.companies.map((company) => (
            <Link
              key={company.id}
              href={`/companies/${company.id}`}
              className="block px-md py-md hover:bg-light-surface-container transition-colors duration-state-change"
            >
              <span className="font-label text-label-md text-light-on-surface">{company.name}</span>
              <span className="font-body text-body-sm text-light-on-surface-variant ml-sm">
                {[company.domain, company.industry].filter(Boolean).join(' · ')}
              </span>
            </Link>
          ))}
        </Group>
      )}

      {results.contacts.length > 0 && (
        <Group heading={`Contacts (${results.contacts.length})`}>
          {results.contacts.map((contact) => (
            <Link
              key={contact.id}
              href={`/contacts/${contact.id}`}
              className="block px-md py-md hover:bg-light-surface-container transition-colors duration-state-change"
            >
              <span className="font-label text-label-md text-light-on-surface">{contact.name}</span>
              <span className="font-body text-body-sm text-light-on-surface-variant ml-sm">
                {[contact.title, contact.email].filter(Boolean).join(' · ')}
              </span>
            </Link>
          ))}
        </Group>
      )}

      {results.deals.length > 0 && (
        <Group heading={`Deals (${results.deals.length})`}>
          {results.deals.map((deal) => (
            <Link
              key={deal.id}
              href="/deals"
              className="block px-md py-md hover:bg-light-surface-container transition-colors duration-state-change"
            >
              <span className="font-label text-label-md text-light-on-surface">{deal.title}</span>
              <span className="font-body text-body-sm text-light-on-surface-variant ml-sm">
                {formatMoney(deal.value_cents, deal.currency)} · {deal.stage}
              </span>
            </Link>
          ))}
        </Group>
      )}

      {results.leads.length > 0 && (
        <Group heading={`Leads (${results.leads.length})`}>
          {results.leads.map((lead) => (
            <Link
              key={lead.id}
              href="/leads"
              className="block px-md py-md hover:bg-light-surface-container transition-colors duration-state-change"
            >
              <span className="font-label text-label-md text-light-on-surface">{lead.name}</span>
              <span className="font-body text-body-sm text-light-on-surface-variant ml-sm">
                {[lead.company, lead.email].filter(Boolean).join(' · ')}
              </span>
            </Link>
          ))}
        </Group>
      )}

      {results.tasks.length > 0 && (
        <Group heading={`Tasks (${results.tasks.length})`}>
          {results.tasks.map((task) => (
            <Link
              key={task.id}
              href="/tasks"
              className="block px-md py-md hover:bg-light-surface-container transition-colors duration-state-change"
            >
              <span className="font-label text-label-md text-light-on-surface">{task.title}</span>
              <span className="font-body text-body-sm text-light-on-surface-variant ml-sm">
                {task.kind} · {task.status}
              </span>
            </Link>
          ))}
        </Group>
      )}
    </div>
  );
}

function Group({ heading, children }: { heading: string; children: React.ReactNode }) {
  return (
    <section className="w-full bg-light-surface border border-light-outline rounded overflow-hidden">
      <h2 className="px-md py-sm border-b border-light-outline bg-light-background font-label text-label-lg text-light-on-surface">
        {heading}
      </h2>
      <div className="divide-y divide-light-outline">{children}</div>
    </section>
  );
}
