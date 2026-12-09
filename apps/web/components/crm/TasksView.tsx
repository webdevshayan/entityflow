'use client';

import { useCallback, useEffect, useState, type FormEvent } from 'react';

import {
  createTask,
  fetchTasks,
  isOverdue,
  patchTaskStatus,
  type Envelope,
  type Task,
} from '@/lib/crm';

import {
  CrmEmpty,
  CrmError,
  CrmLoading,
  ListFooter,
  ResponsiveList,
  cellBase,
  cellMuted,
} from '@/components/crm/states';
import { Icon } from '@/components/icons';

type Status = 'loading' | 'ready' | 'empty' | 'error';

type StatusFilter = '' | 'open' | 'done';

const kindTone: Record<string, string> = {
  call: 'bg-primary-container text-on-primary-container',
  email: 'bg-success-container text-on-success-container',
  note: 'bg-light-surface-container text-light-on-surface',
  todo: 'bg-warning-container text-on-warning-container',
};

const fieldClasses =
  'h-[40px] w-full px-md rounded-sm bg-light-background text-light-on-surface border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary focus:ring-0 transition-colors duration-state-change';

/**
 * Tasks view: calls, emails, notes, and to-dos with due dates. The status
 * filter maps to the API's ?status= contract, completing a task PATCHes the
 * status (the API stamps completed_at and records the feed activity), and
 * overdue rows call it out.
 */
export function TasksView() {
  const [status, setStatus] = useState<Status>('loading');
  const [envelope, setEnvelope] = useState<Envelope<Task> | null>(null);
  const [page, setPage] = useState(1);
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('');
  const [adding, setAdding] = useState(false);
  const [completing, setCompleting] = useState('');
  const [actionError, setActionError] = useState('');
  const [reloadKey, setReloadKey] = useState(0);

  const load = useCallback(
    async (target: number) => {
      setStatus('loading');
      try {
        const result = await fetchTasks(target, 25, statusFilter ? { status: statusFilter } : {});
        setPage(target);
        setEnvelope(result);
        setStatus(result.data.length === 0 && target === 1 ? 'empty' : 'ready');
      } catch {
        setStatus('error');
      }
    },
    [statusFilter],
  );

  useEffect(() => {
    void load(page);
  }, [load, page, reloadKey]);

  const toggleDone = async (task: Task) => {
    setCompleting(task.id);
    setActionError('');
    try {
      await patchTaskStatus(task.id, task.status === 'done' ? 'open' : 'done');
      setReloadKey((key) => key + 1);
    } catch {
      setActionError(`${task.title} could not be updated — retry.`);
    } finally {
      setCompleting('');
    }
  };

  const rows = envelope?.data ?? [];

  return (
    <div className="flex flex-col gap-md">
      <div className="flex flex-wrap items-center justify-between gap-sm">
        <div className="flex items-center gap-sm" role="group" aria-label="Filter tasks by status">
          {(['', 'open', 'done'] as StatusFilter[]).map((option) => (
            <button
              key={option || 'all'}
              type="button"
              aria-pressed={statusFilter === option}
              onClick={() => {
                setStatusFilter(option);
                setPage(1);
              }}
              className={`h-[32px] px-md rounded-sm border font-label text-label-md transition-colors duration-state-change ${
                statusFilter === option
                  ? 'bg-light-primary text-light-on-primary border-light-primary'
                  : 'border-light-outline bg-light-surface text-light-on-surface-variant hover:bg-light-surface-container'
              }`}
            >
              {option || 'all'}
            </button>
          ))}
        </div>
        <button
          type="button"
          onClick={() => setAdding(true)}
          className="inline-flex items-center justify-center gap-sm h-[36px] px-md rounded-sm bg-light-primary text-light-on-primary font-label text-label-md hover:opacity-90 transition-opacity duration-state-change"
        >
          <Icon name="add" className="w-[16px] h-[16px]" />
          Add Task
        </button>
      </div>

      {actionError && (
        <p role="alert" className="font-body text-body-sm text-error">
          {actionError}
        </p>
      )}

      {status === 'loading' && <CrmLoading label="tasks" />}
      {status === 'empty' && (
        <CrmEmpty
          message={statusFilter === 'done' ? 'Nothing completed yet.' : 'No open tasks.'}
          hint="Tasks keep calls, emails, and follow-ups attached to the right deal or lead."
        />
      )}
      {status === 'error' && (
        <CrmError
          message="Tasks could not load — check your connection, then retry."
          onRetry={() => void load(page)}
        />
      )}
      {status === 'ready' && (
        <ResponsiveList
          headers={['Done', 'Task', 'Kind', 'Due', 'Attached to']}
          table={
            <tbody className="divide-y divide-light-outline">
              {rows.map((task) => (
                <tr
                  key={task.id}
                  className="hover:bg-light-surface-container transition-colors duration-state-change"
                >
                  <td className="px-md py-md">
                    <input
                      type="checkbox"
                      aria-label={
                        task.status === 'done' ? `Reopen ${task.title}` : `Complete ${task.title}`
                      }
                      checked={task.status === 'done'}
                      disabled={completing === task.id}
                      onChange={() => void toggleDone(task)}
                      className="w-4 h-4 rounded-sm border-light-outline text-light-primary focus:ring-light-primary"
                    />
                  </td>
                  <td className="px-md py-md font-body text-body-md text-light-on-surface">
                    <span
                      className={
                        task.status === 'done' ? 'line-through text-light-on-surface-variant' : ''
                      }
                    >
                      {task.title}
                    </span>
                  </td>
                  <td className="px-md py-md">
                    <span
                      className={`inline-flex items-center px-sm py-xs rounded-full font-label text-label-md ${kindTone[task.kind] ?? 'bg-light-surface-container text-light-on-surface'}`}
                    >
                      {task.kind}
                    </span>
                  </td>
                  <td className={cellMuted}>
                    <span className={isOverdue(task) ? 'text-error' : ''}>{formatDue(task)}</span>
                  </td>
                  <td className={cellBase}>
                    {task.entity_id ? `${task.entity_type} · ${task.entity_id.slice(0, 8)}` : '—'}
                  </td>
                </tr>
              ))}
            </tbody>
          }
          cards={rows.map((task) => (
            <div key={task.id} className="px-md py-md flex items-start gap-sm">
              <input
                type="checkbox"
                aria-label={
                  task.status === 'done' ? `Reopen ${task.title}` : `Complete ${task.title}`
                }
                checked={task.status === 'done'}
                disabled={completing === task.id}
                onChange={() => void toggleDone(task)}
                className="mt-xs w-4 h-4 rounded-sm border-light-outline text-light-primary focus:ring-light-primary"
              />
              <div className="flex-1 min-w-0">
                <div
                  className={`font-body text-body-md text-light-on-surface break-words ${task.status === 'done' ? 'line-through text-light-on-surface-variant' : ''}`}
                >
                  {task.title}
                </div>
                <div className="flex flex-wrap items-center gap-xs mt-xs">
                  <span
                    className={`inline-flex items-center px-sm py-xs rounded-full font-label text-label-md ${kindTone[task.kind] ?? 'bg-light-surface-container text-light-on-surface'}`}
                  >
                    {task.kind}
                  </span>
                  <span
                    className={`font-body text-body-sm ${isOverdue(task) ? 'text-error' : 'text-light-on-surface-variant'}`}
                  >
                    {formatDue(task)}
                  </span>
                </div>
              </div>
            </div>
          ))}
          footer={
            <ListFooter
              page={page}
              pageSize={envelope?.pageSize ?? 25}
              total={envelope?.total ?? 0}
              totalPages={envelope?.totalPages ?? 1}
              onNavigate={(target) => void load(target)}
            />
          }
        />
      )}

      {adding && (
        <AddTaskModal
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

/** formatDue renders the RFC3339 due date as a short local string. */
function formatDue(task: Task): string {
  if (!task.due_at) {
    return '—';
  }
  const due = new Date(task.due_at);
  if (Number.isNaN(due.getTime())) {
    return '—';
  }

  return due.toLocaleString('en-US', {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  });
}

/** Add Task modal: title required; the optional due datetime wires as RFC3339. */
function AddTaskModal({ onClose, onCreated }: { onClose: () => void; onCreated: () => void }) {
  const [title, setTitle] = useState('');
  const [kind, setKind] = useState('todo');
  const [due, setDue] = useState('');
  const [notes, setNotes] = useState('');
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);

  const create = async () => {
    if (!title.trim()) {
      setError('Title is required.');
      return;
    }
    if (due && Number.isNaN(new Date(due).getTime())) {
      setError('The due date is not a valid date/time.');
      return;
    }
    setPending(true);
    setError('');
    try {
      await createTask({
        title: title.trim(),
        kind,
        due_at: due ? new Date(due).toISOString() : null,
        entity_type: '',
        entity_id: '',
        notes,
      });
      onCreated();
    } catch {
      setError('The task could not be saved — check your connection, then retry.');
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
        aria-label="Add task"
        className="relative z-10 w-full max-w-[420px] bg-light-surface text-light-on-surface border border-light-outline rounded shadow-[0_4px_12px_rgba(0,0,0,0.08)] max-h-[90vh] overflow-y-auto"
      >
        <header className="flex items-center justify-between px-lg py-md border-b border-light-outline">
          <h2 className="font-headline text-headline-md text-light-on-surface">Add Task</h2>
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
              <span className="font-label text-label-md text-light-on-surface">Task</span>
              <input
                type="text"
                required
                value={title}
                onChange={(event) => setTitle(event.target.value)}
                placeholder="Call Globex about renewal"
                className={fieldClasses}
              />
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Kind</span>
              <select
                value={kind}
                onChange={(event) => setKind(event.target.value)}
                className={fieldClasses}
              >
                {['call', 'email', 'note', 'todo'].map((option) => (
                  <option key={option} value={option}>
                    {option}
                  </option>
                ))}
              </select>
            </label>
            <label className="flex flex-col gap-sm w-full">
              <span className="font-label text-label-md text-light-on-surface">Due (optional)</span>
              <input
                type="datetime-local"
                value={due}
                onChange={(event) => setDue(event.target.value)}
                className={fieldClasses}
              />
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
                {pending ? 'Saving…' : 'Save task'}
              </button>
            </div>
          </div>
        </form>
      </section>
    </div>
  );
}
