'use client';

import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';

import {
  createDeal,
  DEAL_STAGES,
  formatValue,
  listCompanies,
  listDeals,
  moveDealStage,
  STAGE_LABELS,
  type Deal,
} from '@/lib/crm';

import { fieldClass, Modal, primaryButtonClass } from '@/components/Modal';
import { Icon } from '@/components/icons';

/**
 * The deals pipeline as a kanban board: one column per stage, cards carrying
 * the deal's value, close date, and company, with one-tap stage moves that
 * drive PATCH /api/deals/{id}/stage. Below 640px the stage columns stack
 * vertically as full-width cards (issue #62 deep audit — no horizontal
 * scrolling region); from 640px up they share the row width. Terminal deals
 * (won/lost) accept no further moves — the API answers 409, and the board
 * disables the controls ahead of time.
 */
export function DealsBoard({
  filter = '',
  focusDealId = '',
}: {
  filter?: string;
  focusDealId?: string;
}) {
  const [deals, setDeals] = useState<Deal[]>([]);
  const [companies, setCompanies] = useState<Record<string, string>>({});
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [adding, setAdding] = useState(false);
  const [movingId, setMovingId] = useState<string | null>(null);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      const [dealsEnvelope, companiesEnvelope] = await Promise.all([
        listDeals({ pageSize: 100 }),
        listCompanies(),
      ]);
      const names: Record<string, string> = {};
      for (const company of companiesEnvelope.data) {
        names[company.id] = company.name;
      }
      setCompanies(names);
      setDeals(dealsEnvelope.data);
      setStatus('ready');
    } catch {
      setStatus('error');
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const move = async (deal: Deal, direction: -1 | 1) => {
    const currentIndex = DEAL_STAGES.indexOf(deal.stage);
    const nextStage = DEAL_STAGES[currentIndex + direction];
    if (!nextStage || movingId) {
      return;
    }
    setMovingId(deal.id);
    setError('');
    try {
      const updated = await moveDealStage(deal.id, nextStage);
      setDeals((prev) => prev.map((row) => (row.id === deal.id ? updated : row)));
    } catch (err) {
      setError(
        err instanceof Error && err.message === 'deal_closed'
          ? 'This deal is closed and cannot move again.'
          : 'Could not move the deal — please retry.',
      );
    } finally {
      setMovingId(null);
    }
  };

  const query = filter.trim().toLowerCase();
  const visible = useMemo(
    () =>
      query
        ? deals.filter((deal) =>
            `${deal.name} ${companies[deal.company_id ?? ''] ?? ''}`.toLowerCase().includes(query),
          )
        : deals,
    [deals, companies, query],
  );

  if (status === 'loading') {
    return (
      <div className="flex flex-col gap-md" role="status" aria-live="polite">
        <span className="sr-only">Loading deals</span>
        <div
          className="h-24 w-full bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
        <div
          className="h-24 w-2/3 bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
      </div>
    );
  }
  if (status === 'error') {
    return (
      <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
        <Icon name="warning" className="w-[32px] h-[32px] text-error" />
        <p className="font-body text-body-md text-light-on-surface">
          Something went wrong loading the pipeline. Please retry.
        </p>
        <button type="button" onClick={() => void load()} className={primaryButtonClass}>
          <Icon name="refresh" className="w-[18px] h-[18px]" />
          Retry
        </button>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-md min-w-0">
      <div className="flex items-center justify-between gap-md">
        <p className="font-body text-body-sm text-light-on-surface-variant">
          {visible.length} deal{visible.length === 1 ? '' : 's'} ·{' '}
          {formatValue(visible.reduce((sum, deal) => sum + deal.value_cents, 0))} total
        </p>
        <button type="button" onClick={() => setAdding(true)} className={primaryButtonClass}>
          <Icon name="add" className="w-[18px] h-[18px]" />
          New deal
        </button>
      </div>
      {error && (
        <p role="alert" className="font-body text-body-sm text-error">
          {error}
        </p>
      )}

      {deals.length === 0 ? (
        <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
          <Icon name="join_full" className="w-[32px] h-[32px] text-light-on-surface-variant" />
          <p className="font-body text-body-md text-light-on-surface">
            No deals in the pipeline yet. Create the first opportunity to see the board light up.
          </p>
        </div>
      ) : (
        <div className="ef-kanban" role="list" aria-label="Deal pipeline stages">
          {DEAL_STAGES.map((stage) => {
            const stageDeals = visible.filter((deal) => deal.stage === stage);

            return (
              <section
                key={stage}
                role="listitem"
                aria-label={`${STAGE_LABELS[stage]} stage`}
                className="bg-light-surface border border-light-outline rounded flex flex-col min-w-0"
              >
                <header className="flex items-center justify-between px-md py-sm border-b border-light-outline gap-sm">
                  <h2 className="font-label text-label-lg text-light-on-surface">
                    {STAGE_LABELS[stage]}
                  </h2>
                  <span className="font-label text-label-md text-light-on-surface-variant tabular-nums">
                    {stageDeals.length}
                  </span>
                </header>
                <div className="p-sm flex flex-col gap-sm min-h-[80px]">
                  {stageDeals.map((deal) => (
                    <DealCard
                      key={deal.id}
                      deal={deal}
                      companyName={companies[deal.company_id ?? ''] ?? ''}
                      moving={movingId === deal.id}
                      focused={deal.id === focusDealId}
                      onMove={(direction) => void move(deal, direction)}
                    />
                  ))}
                  {stageDeals.length === 0 && (
                    <p className="font-body text-body-sm text-light-on-surface-variant px-sm py-sm">
                      No deals here.
                    </p>
                  )}
                </div>
              </section>
            );
          })}
        </div>
      )}

      {adding && (
        <AddDealModal
          companies={Object.entries(companies).map(([id, name]) => ({ id, name }))}
          onClose={() => setAdding(false)}
          onCreated={(deal) => {
            setAdding(false);
            setDeals((prev) => [deal, ...prev]);
          }}
        />
      )}
    </div>
  );
}

function DealCard({
  deal,
  companyName,
  moving,
  focused,
  onMove,
}: {
  deal: Deal;
  companyName: string;
  moving: boolean;
  focused: boolean;
  onMove: (direction: -1 | 1) => void;
}) {
  const currentIndex = DEAL_STAGES.indexOf(deal.stage);
  const terminal = deal.stage === 'won' || deal.stage === 'lost';

  return (
    <article
      id={`deal-${deal.id}`}
      aria-current={focused ? 'true' : undefined}
      className={`bg-light-surface-container rounded p-sm flex flex-col gap-xs ${
        focused ? 'ring-2 ring-light-primary' : ''
      }`}
    >
      <div className="flex items-start justify-between gap-sm min-w-0">
        <h3 className="font-label text-label-lg text-light-on-surface break-words min-w-0">
          {deal.name}
        </h3>
        <span className="font-label text-label-md text-light-on-surface-variant tabular-nums shrink-0">
          {formatValue(deal.value_cents)}
        </span>
      </div>
      <p className="font-body text-body-sm text-light-on-surface-variant">
        {companyName || 'No company'}
        {deal.close_date ? ` · closes ${deal.close_date}` : ''}
      </p>
      {!terminal && (
        <div className="flex items-center gap-sm" aria-label={`Move ${deal.name} between stages`}>
          <button
            type="button"
            aria-label={`Move ${deal.name} back a stage`}
            disabled={moving || currentIndex <= 0}
            onClick={() => onMove(-1)}
            className="inline-flex items-center justify-center w-[28px] h-[28px] rounded-sm border border-light-outline bg-light-surface text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface disabled:opacity-40 transition-colors duration-state-change"
          >
            <Icon name="arrow_back" className="w-[14px] h-[14px]" />
          </button>
          <span className="font-label text-label-sm text-light-on-surface-variant">
            {STAGE_LABELS[deal.stage]}
          </span>
          <button
            type="button"
            aria-label={`Move ${deal.name} forward a stage`}
            disabled={moving || currentIndex >= DEAL_STAGES.length - 2}
            onClick={() => onMove(1)}
            className="inline-flex items-center justify-center w-[28px] h-[28px] rounded-sm border border-light-outline bg-light-surface text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface disabled:opacity-40 transition-colors duration-state-change"
          >
            <Icon name="arrow_upward" className="w-[14px] h-[14px] rotate-90" />
          </button>
        </div>
      )}
      {terminal && (
        <p className="font-label text-label-sm text-light-on-surface-variant">
          {deal.stage === 'won' ? 'Won — pipeline complete' : 'Lost — pipeline complete'}
        </p>
      )}
    </article>
  );
}

function AddDealModal({
  companies,
  onClose,
  onCreated,
}: {
  companies: Array<{ id: string; name: string }>;
  onClose: () => void;
  onCreated: (deal: Deal) => void;
}) {
  const [name, setName] = useState('');
  const [companyId, setCompanyId] = useState('');
  const [value, setValue] = useState('');
  const [closeDate, setCloseDate] = useState('');
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!name.trim() || pending) {
      return;
    }
    const dollars = Number.parseFloat(value);
    if (value.trim() !== '' && (!Number.isFinite(dollars) || dollars < 0)) {
      setError('Enter a valid, non-negative deal value.');
      return;
    }
    setPending(true);
    setError('');
    try {
      const created = await createDeal({
        name: name.trim(),
        company_id: companyId || undefined,
        value_cents: value.trim() === '' ? 0 : Math.round(dollars * 100),
        close_date: closeDate || undefined,
      });
      onCreated(created);
    } catch {
      setError('Could not create the deal — please retry.');
      setPending(false);
    }
  };

  return (
    <Modal title="New deal" onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-md">
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Deal name</span>
          <input
            type="text"
            required
            value={name}
            onChange={(event) => setName(event.target.value)}
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Company (optional)</span>
          <select
            value={companyId}
            onChange={(event) => setCompanyId(event.target.value)}
            className={fieldClass}
          >
            <option value="">No company</option>
            {companies.map((company) => (
              <option key={company.id} value={company.id}>
                {company.name}
              </option>
            ))}
          </select>
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">
            Value in USD (optional)
          </span>
          <input
            type="number"
            min="0"
            step="0.01"
            inputMode="decimal"
            value={value}
            onChange={(event) => setValue(event.target.value)}
            placeholder="25000"
            className={fieldClass}
          />
        </label>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">
            Close date (optional)
          </span>
          <input
            type="date"
            value={closeDate}
            onChange={(event) => setCloseDate(event.target.value)}
            className={fieldClass}
          />
        </label>
        {error && (
          <p role="alert" className="font-body text-body-sm text-error">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-sm">
          <button
            type="button"
            onClick={onClose}
            className="font-label text-label-md text-light-on-surface-variant hover:text-light-on-surface px-md"
          >
            Cancel
          </button>
          <button type="submit" disabled={pending || !name.trim()} className={primaryButtonClass}>
            {pending ? 'Creating…' : 'Create deal'}
          </button>
        </div>
      </form>
    </Modal>
  );
}
