'use client';

import { useCallback, useEffect, useState, type FormEvent } from 'react';

import {
  DEAL_STAGES,
  createDeal,
  daysSince,
  fetchDealsBoard,
  formatMoney,
  patchDealStage,
  type Deal,
  type DealStage,
  type DealsBoard,
} from '@/lib/crm';

import { CrmEmpty, CrmError, CrmLoading } from '@/components/crm/states';
import { Icon } from '@/components/icons';

type Status = 'loading' | 'ready' | 'empty' | 'error';

const stageTone: Record<DealStage, string> = {
  new: 'bg-light-surface-container text-light-on-surface',
  qualified: 'bg-success-container text-on-success-container',
  proposal: 'bg-primary-container text-on-primary-container',
  negotiation: 'bg-warning-container text-on-warning-container',
  won: 'bg-success-container text-on-success-container',
  lost: 'bg-error-container text-on-error-container',
};

const stalledTone: Record<'fresh' | 'warm' | 'stalled', string> = {
  fresh: 'text-light-on-surface-variant',
  warm: 'text-warning',
  stalled: 'text-error',
};

const fieldClasses =
  'h-[40px] w-full px-md rounded-sm bg-light-background text-light-on-surface border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change';

/**
 * Deals board: the pipeline as kanban columns, one per stage of the closed
 * stage list. Each card carries its value, days-in-stage stall badge, and a
 * stage select that moves the deal through PATCH — the API re-stamps the
 * stage-entry time, which is what the stall badge and the agent layer read.
 * Columns stack under 640px and go side-by-side above, so the board never
 * scrolls horizontally.
 */
export function DealsBoard() {
  const [status, setStatus] = useState<Status>('loading');
  const [board, setBoard] = useState<DealsBoard | null>(null);
  const [moving, setMoving] = useState('');
  const [moveError, setMoveError] = useState('');
  const [adding, setAdding] = useState(false);
  const [reloadKey, setReloadKey] = useState(0);

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      const result = await fetchDealsBoard();
      setBoard(result);
      setStatus(result.total === 0 ? 'empty' : 'ready');
    } catch {
      setStatus('error');
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load, reloadKey]);

  const move = async (deal: Deal, stage: DealStage) => {
    if (stage === deal.stage) {
      return;
    }
    setMoving(deal.id);
    setMoveError('');
    try {
      await patchDealStage(deal.id, stage);
      await load();
    } catch {
      setMoveError(`${deal.title} could not move to ${stage} — retry from the board.`);
    } finally {
      setMoving('');
    }
  };

  if (status === 'loading') {
    return <CrmLoading label="the pipeline" />;
  }
  if (status === 'empty') {
    return (
      <div className="flex flex-col gap-md">
        <CrmEmpty
          message="The pipeline is empty."
          hint="Add the first deal — it lands in the New column."
        />
        <AddDealButton onAdd={() => setAdding(true)} />
      </div>
    );
  }
  if (status === 'error') {
    return (
      <CrmError
        message="The board could not load — check your connection, then retry."
        onRetry={() => void load()}
      />
    );
  }

  return (
    <div className="flex flex-col gap-md">
      {moveError && (
        <p role="alert" className="font-body text-body-sm text-error">
          {moveError}
        </p>
      )}
      <div className="flex items-center justify-between">
        <p className="font-body text-body-sm text-light-on-surface-variant tabular-nums">
          {board?.total ?? 0} deals in pipeline
        </p>
        <AddDealButton onAdd={() => setAdding(true)} />
      </div>

      <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-md">
        {DEAL_STAGES.map((stage) => {
          const deals = board?.board[stage] ?? [];

          return (
            <section
              key={stage}
              aria-label={`${stage} column`}
              className="bg-light-surface border border-light-outline rounded flex flex-col"
            >
              <header className="flex items-center justify-between px-md py-sm border-b border-light-outline">
                <div className="flex items-center gap-sm">
                  <span
                    className={`inline-flex items-center px-sm py-xs rounded-full font-label text-label-md ${stageTone[stage]}`}
                  >
                    {stage}
                  </span>
                  <span className="font-label text-label-md text-light-on-surface-variant tabular-nums">
                    {deals.length}
                  </span>
                </div>
              </header>
              <div className="flex flex-col gap-sm p-sm min-h-[64px]">
                {deals.length === 0 && (
                  <p className="font-body text-body-sm text-light-on-surface-variant px-sm py-sm">
                    No deals here.
                  </p>
                )}
                {deals.map((deal) => (
                  <DealCard
                    key={deal.id}
                    deal={deal}
                    moving={moving === deal.id}
                    onMove={(target) => void move(deal, target)}
                  />
                ))}
              </div>
            </section>
          );
        })}
      </div>

      {adding && (
        <AddDealModal
          onClose={() => setAdding(false)}
          onCreated={() => {
            setAdding(false);
            setReloadKey((key) => key + 1);
          }}
        />
      )}
    </div>
  );
}

function AddDealButton({ onAdd }: { onAdd: () => void }) {
  return (
    <button
      type="button"
      onClick={onAdd}
      className="inline-flex items-center justify-center gap-sm h-[36px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-md hover:opacity-90 transition-opacity duration-state-change"
    >
      <Icon name="add" className="w-[16px] h-[16px]" />
      Add Deal
    </button>
  );
}

function DealCard({
  deal,
  moving,
  onMove,
}: {
  deal: Deal;
  moving: boolean;
  onMove: (stage: DealStage) => void;
}) {
  const days = daysSince(deal.stage_entered_at);
  const stalled = days >= 14 && deal.stage !== 'won' && deal.stage !== 'lost';
  const tone = days >= 14 ? 'stalled' : days >= 7 ? 'warm' : 'fresh';

  return (
    <article className="bg-light-background border border-light-outline rounded-sm p-md flex flex-col gap-xs">
      <div className="flex items-start justify-between gap-sm">
        <h3 className="font-label text-label-lg text-light-on-surface break-words">{deal.title}</h3>
        <span className="font-label text-label-md text-light-on-surface tabular-nums shrink-0">
          {formatMoney(deal.value_cents, deal.currency)}
        </span>
      </div>
      <div className={`font-body text-body-sm ${stalledTone[tone]}`}>
        {days === 0
          ? 'entered stage today'
          : `${days} day${days === 1 ? '' : 's'} in ${deal.stage}`}
        {stalled ? ' · stalled' : ''}
      </div>
      <label className="flex items-center gap-sm">
        <span className="sr-only">Move {deal.title} to stage</span>
        <select
          value={deal.stage}
          disabled={moving}
          onChange={(event) => onMove(event.target.value as DealStage)}
          className="h-[32px] flex-1 px-sm rounded-sm bg-light-surface text-light-on-surface border border-light-outline font-label text-label-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change disabled:opacity-60"
        >
          {DEAL_STAGES.map((stage) => (
            <option key={stage} value={stage}>
              {stage}
            </option>
          ))}
        </select>
        {moving && (
          <Icon
            name="progress_activity"
            className="w-[16px] h-[16px] animate-spin text-light-on-surface-variant"
          />
        )}
      </label>
    </article>
  );
}

/** Add Deal modal: title required; value entered in dollars, wired as cents. */
function AddDealModal({ onClose, onCreated }: { onClose: () => void; onCreated: () => void }) {
  const [title, setTitle] = useState('');
  const [value, setValue] = useState('');
  const [stage, setStage] = useState<DealStage>('new');
  const [notes, setNotes] = useState('');
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);

  const create = async () => {
    if (!title.trim()) {
      setError('Title is required.');
      return;
    }
    if (value && !(Number.parseFloat(value) >= 0)) {
      setError('Value must be zero or a positive number.');
      return;
    }
    setPending(true);
    setError('');
    try {
      await createDeal({
        title: title.trim(),
        company_id: '',
        contact_id: '',
        value,
        stage,
        notes,
      });
      onCreated();
    } catch {
      setError('The deal could not be saved — check your connection, then retry.');
      setPending(false);
    }
  };

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    void create();
  };

  return (
    <div className="fixed inset-0 z-30 flex items-center justify-center p-lg">
      <div aria-hidden="true" className="absolute inset-0 bg-light-primary/50" onClick={onClose} />
      <section
        role="dialog"
        aria-modal="true"
        aria-label="Add deal"
        className="relative z-10 w-full max-w-[420px] bg-light-surface text-light-on-surface border border-light-outline rounded shadow-[0_4px_12px_rgba(0,0,0,0.08)] max-h-[90vh] overflow-y-auto"
      >
        <header className="flex items-center justify-between px-lg py-md border-b border-light-outline">
          <h2 className="font-headline text-headline-md text-light-on-surface">Add Deal</h2>
          <button
            type="button"
            aria-label="Close dialog"
            onClick={onClose}
            className="inline-flex items-center justify-center w-[32px] h-[32px] rounded-sm text-light-on-surface-variant hover:text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
          >
            <Icon name="close" className="w-[18px] h-[18px]" />
          </button>
        </header>
        <form onSubmit={handleSubmit} noValidate>
          <div className="p-lg flex flex-col gap-md">
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Title</span>
              <input
                type="text"
                required
                value={title}
                onChange={(event) => setTitle(event.target.value)}
                className={fieldClasses}
              />
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Value (USD)</span>
              <input
                type="text"
                inputMode="decimal"
                value={value}
                onChange={(event) => setValue(event.target.value)}
                placeholder="1200.00"
                className={fieldClasses}
              />
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Stage</span>
              <select
                value={stage}
                onChange={(event) => setStage(event.target.value as DealStage)}
                className={fieldClasses}
              >
                {DEAL_STAGES.map((option) => (
                  <option key={option} value={option}>
                    {option}
                  </option>
                ))}
              </select>
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Notes</span>
              <textarea
                value={notes}
                onChange={(event) => setNotes(event.target.value)}
                rows={3}
                className="w-full p-md rounded-sm bg-light-background text-light-on-surface border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change"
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
                className="h-[36px] px-md rounded-sm border border-light-outline font-label text-label-md text-light-on-surface hover:bg-light-surface-container transition-colors duration-state-change"
              >
                Cancel
              </button>
              <button
                type="submit"
                disabled={pending}
                className="h-[36px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-md hover:opacity-90 disabled:opacity-60 transition-opacity duration-state-change"
              >
                {pending ? 'Saving…' : 'Save deal'}
              </button>
            </div>
          </div>
        </form>
      </section>
    </div>
  );
}
