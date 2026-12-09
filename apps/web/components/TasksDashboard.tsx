'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState, type FormEvent } from 'react';

import {
  createTask,
  deleteTask,
  listCompanies,
  listContacts,
  listDeals,
  listTasks,
  TASK_TYPES,
  updateTask,
  type EntityType,
  type Task,
  type TaskType,
} from '@/lib/crm';
import { fetchLeads } from '@/lib/leads';

import { fieldClass, Modal, primaryButtonClass } from '@/components/Modal';
import { Icon } from '@/components/icons';

/**
 * Tasks workspace: every call/email/note activity in one filterable list,
 * backed by GET /api/tasks?type=&status=. Rows toggle done (PATCH), delete,
 * and link through to the owning entity's detail page. On mobile the table
 * collapses to stacked cards (cells self-labeled via data-label). Filters
 * are server-side — the query params travel to the store, not a client-side
 * mask — so the counts stay honest.
 */

const ENTITY_TYPES_UI: Array<{ value: EntityType | ''; label: string }> = [
  { value: '', label: 'No link' },
  { value: 'lead', label: 'Lead' },
  { value: 'company', label: 'Company' },
  { value: 'contact', label: 'Contact' },
  { value: 'deal', label: 'Deal' },
];

/** Where a linked entity lives in the app. */
function entityHref(entityType?: EntityType | string, entityId?: string): string | null {
  if (!entityType || !entityId) {
    return null;
  }
  switch (entityType) {
    case 'lead':
      return `/leads/${encodeURIComponent(entityId)}`;
    case 'company':
      return `/companies/${encodeURIComponent(entityId)}`;
    case 'contact':
      return `/contacts/${encodeURIComponent(entityId)}`;
    case 'deal':
      return `/deals?deal=${encodeURIComponent(entityId)}`;
    default:
      return null;
  }
}

type StatusFilter = '' | 'open' | 'done';
type TypeFilter = '' | TaskType;

export function TasksDashboard() {
  const [tasks, setTasks] = useState<Task[]>([]);
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('open');
  const [typeFilter, setTypeFilter] = useState<TypeFilter>('');
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      const envelope = await listTasks({
        status: (statusFilter || undefined) as 'open' | 'done' | undefined,
        type: (typeFilter || undefined) as TaskType | undefined,
        pageSize: 100,
      });
      setTasks(envelope.data);
      setStatus('ready');
    } catch {
      setStatus('error');
    }
  }, [statusFilter, typeFilter]);

  useEffect(() => {
    void load();
  }, [load]);

  const toggleDone = async (task: Task) => {
    setError('');
    try {
      const updated = await updateTask(task.id, {
        status: task.status === 'done' ? 'open' : 'done',
      });
      setTasks((prev) =>
        // A completed task leaves the open view; an open one reappears there.
        statusFilter && statusFilter !== updated.status
          ? prev.filter((row) => row.id !== task.id)
          : prev.map((row) => (row.id === task.id ? updated : row)),
      );
    } catch {
      setError('Could not update the task — please retry.');
    }
  };

  const remove = async (id: string) => {
    setError('');
    try {
      await deleteTask(id);
      setTasks((prev) => prev.filter((task) => task.id !== id));
    } catch {
      setError('Could not delete the task — please retry.');
    }
  };

  if (status === 'loading') {
    return (
      <div className="flex flex-col gap-md" role="status" aria-live="polite">
        <span className="sr-only">Loading tasks</span>
        <div
          className="h-6 w-1/3 bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
        <div
          className="h-6 w-2/3 bg-light-surface-container rounded-sm animate-pulse"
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
          Something went wrong loading tasks. Please retry.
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
      <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-md">
        <div className="flex flex-wrap items-center gap-sm">
          <label className="flex items-center gap-sm">
            <span className="font-label text-label-md text-light-on-surface-variant">Status</span>
            <select
              aria-label="Filter tasks by status"
              value={statusFilter}
              onChange={(event) => setStatusFilter(event.target.value as StatusFilter)}
              className="h-[36px] px-sm rounded-sm bg-light-surface text-light-on-surface border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary transition-colors duration-state-change"
            >
              <option value="">All</option>
              <option value="open">Open</option>
              <option value="done">Done</option>
            </select>
          </label>
          <label className="flex items-center gap-sm">
            <span className="font-label text-label-md text-light-on-surface-variant">Type</span>
            <select
              aria-label="Filter tasks by type"
              value={typeFilter}
              onChange={(event) => setTypeFilter(event.target.value as TypeFilter)}
              className="h-[36px] px-sm rounded-sm bg-light-surface text-light-on-surface border border-light-outline font-body text-body-md focus:outline-none focus:border-2 focus:border-light-primary transition-colors duration-state-change"
            >
              <option value="">All</option>
              {TASK_TYPES.map((type) => (
                <option key={type} value={type}>
                  {type}
                </option>
              ))}
            </select>
          </label>
        </div>
        <button type="button" onClick={() => setAdding(true)} className={primaryButtonClass}>
          <Icon name="add" className="w-[18px] h-[18px]" />
          New task
        </button>
      </div>
      {error && (
        <p role="alert" className="font-body text-body-sm text-error">
          {error}
        </p>
      )}

      {tasks.length === 0 ? (
        <div className="bg-light-surface border border-light-outline rounded p-xl flex flex-col items-center gap-md text-center">
          <Icon name="check_circle" className="w-[32px] h-[32px] text-light-on-surface-variant" />
          <p className="font-body text-body-md text-light-on-surface">
            Nothing here. Create a task, or run the auto-task agent to generate follow-ups.
          </p>
        </div>
      ) : (
        <div className="w-full bg-light-surface border border-light-outline rounded overflow-hidden">
          <div className="overflow-x-auto ef-scroll-x">
            <table className="ef-table-cards w-full border-collapse text-left">
              <caption className="sr-only">Tasks and activities for your tenant</caption>
              <thead>
                <tr className="border-b border-light-outline bg-light-background">
                  {['Subject', 'Type', 'Due', 'Assignee', 'Linked to', 'Status'].map((header) => (
                    <th
                      key={header}
                      scope="col"
                      className="px-md py-sm font-label text-label-md text-light-on-surface-variant"
                    >
                      <span>{header}</span>
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-light-outline">
                {tasks.map((task) => {
                  const href = entityHref(task.entity_type, task.entity_id);

                  return (
                    <tr
                      key={task.id}
                      className="hover:bg-light-surface-container transition-colors duration-state-change"
                    >
                      <td
                        data-label="Subject"
                        className="px-md py-md font-body text-body-md text-light-on-surface"
                      >
                        <span className="flex items-start justify-between gap-md">
                          <span
                            className={`break-words min-w-0 ${task.status === 'done' ? 'line-through text-light-on-surface-variant' : ''}`}
                          >
                            {task.subject}
                            {task.notes && (
                              <span className="block font-body text-body-sm text-light-on-surface-variant">
                                {task.notes}
                              </span>
                            )}
                          </span>
                          <span className="flex items-center gap-xs shrink-0">
                            <button
                              type="button"
                              aria-label={
                                task.status === 'done'
                                  ? `Reopen ${task.subject}`
                                  : `Mark ${task.subject} done`
                              }
                              onClick={() => void toggleDone(task)}
                              className="text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
                            >
                              <Icon
                                name={task.status === 'done' ? 'check_circle' : 'progress_activity'}
                                className={`w-[16px] h-[16px] ${task.status === 'done' ? 'text-success' : ''}`}
                              />
                            </button>
                            <button
                              type="button"
                              aria-label={`Delete ${task.subject}`}
                              onClick={() => void remove(task.id)}
                              className="text-light-on-surface-variant hover:text-error transition-colors duration-state-change"
                            >
                              <Icon name="close" className="w-[16px] h-[16px]" />
                            </button>
                          </span>
                        </span>
                      </td>
                      <td
                        data-label="Type"
                        className="px-md py-md font-body text-body-md text-light-on-surface-variant uppercase"
                      >
                        {task.type}
                      </td>
                      <td
                        data-label="Due"
                        className="px-md py-md font-body text-body-md text-light-on-surface"
                      >
                        {task.due_date || '—'}
                      </td>
                      <td
                        data-label="Assignee"
                        className="px-md py-md font-body text-body-md text-light-on-surface-variant"
                      >
                        {task.assigned_to || '—'}
                      </td>
                      <td
                        data-label="Linked to"
                        className="px-md py-md font-body text-body-md text-light-on-surface"
                      >
                        {href ? (
                          <Link href={href} className="hover:underline underline-offset-2">
                            {task.entity_type} {task.entity_id?.slice(0, 8) ?? ''}
                          </Link>
                        ) : (
                          '—'
                        )}
                      </td>
                      <td data-label="Status" className="px-md py-md">
                        <span
                          className={`inline-flex items-center px-sm py-xs rounded-full font-label text-label-md ${
                            task.status === 'done'
                              ? 'bg-success-container text-on-success-container'
                              : 'bg-light-surface-container text-light-on-surface'
                          }`}
                        >
                          {task.status}
                        </span>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {adding && (
        <AddTaskModal
          onClose={() => setAdding(false)}
          onCreated={(task) => {
            setAdding(false);
            // The new row may not match the active filter — reload keeps the
            // server-side filter and the list in agreement.
            void load();
            setTasks((prev) => (prev.some((row) => row.id === task.id) ? prev : [task, ...prev]));
          }}
        />
      )}
    </div>
  );
}

function AddTaskModal({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (task: Task) => void;
}) {
  const [type, setType] = useState<TaskType>('call');
  const [subject, setSubject] = useState('');
  const [notes, setNotes] = useState('');
  const [dueDate, setDueDate] = useState('');
  const [assignedTo, setAssignedTo] = useState('');
  const [entityType, setEntityType] = useState<EntityType | ''>('');
  const [entityId, setEntityId] = useState('');
  const [entityOptions, setEntityOptions] = useState<
    Record<string, Array<{ id: string; name: string }>>
  >({});
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');

  // One capped page of each collection feeds the optional entity link.
  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const [companies, contacts, deals, leadsEnvelope] = await Promise.all([
          listCompanies(),
          listContacts({ pageSize: 100 }),
          listDeals({ pageSize: 100 }),
          fetchLeads(1, 100),
        ]);
        if (cancelled) {
          return;
        }
        setEntityOptions({
          lead: leadsEnvelope.data.map((row) => ({ id: row.id, name: row.name })),
          company: companies.data.map((row) => ({ id: row.id, name: row.name })),
          contact: contacts.data.map((row) => ({ id: row.id, name: row.name })),
          deal: deals.data.map((row) => ({ id: row.id, name: row.name })),
        });
      } catch {
        // The picker stays empty; the task can still be created unlinked.
      }
    })();

    return () => {
      cancelled = true;
    };
  }, []);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!subject.trim() || pending) {
      return;
    }
    setPending(true);
    setError('');
    try {
      const created = await createTask({
        type,
        subject: subject.trim(),
        notes: notes.trim() || undefined,
        due_date: dueDate || undefined,
        assigned_to: assignedTo.trim() || undefined,
        entity_type: entityType || undefined,
        entity_id: entityType ? entityId || undefined : undefined,
      });
      onCreated(created);
    } catch {
      setError('Could not create the task — please retry.');
      setPending(false);
    }
  };

  const recordOptions = entityType ? (entityOptions[entityType] ?? []) : [];

  return (
    <Modal title="New task" onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-md">
        <div className="flex flex-col sm:flex-row gap-md">
          <label className="flex flex-col gap-xs sm:w-[140px]">
            <span className="font-label text-label-md text-light-on-surface">Type</span>
            <select
              value={type}
              onChange={(event) => setType(event.target.value as TaskType)}
              className={fieldClass}
            >
              {TASK_TYPES.map((option) => (
                <option key={option} value={option}>
                  {option}
                </option>
              ))}
            </select>
          </label>
          <label className="flex flex-col gap-xs flex-1">
            <span className="font-label text-label-md text-light-on-surface">Subject</span>
            <input
              type="text"
              required
              value={subject}
              onChange={(event) => setSubject(event.target.value)}
              className={fieldClass}
            />
          </label>
        </div>
        <label className="flex flex-col gap-xs">
          <span className="font-label text-label-md text-light-on-surface">Notes (optional)</span>
          <textarea
            value={notes}
            onChange={(event) => setNotes(event.target.value)}
            rows={3}
            className={fieldClass}
          />
        </label>
        <div className="flex flex-col sm:flex-row gap-md">
          <label className="flex flex-col gap-xs sm:w-[180px]">
            <span className="font-label text-label-md text-light-on-surface">
              Due date (optional)
            </span>
            <input
              type="date"
              value={dueDate}
              onChange={(event) => setDueDate(event.target.value)}
              className={fieldClass}
            />
          </label>
          <label className="flex flex-col gap-xs flex-1">
            <span className="font-label text-label-md text-light-on-surface">
              Assigned to (optional)
            </span>
            <input
              type="text"
              value={assignedTo}
              onChange={(event) => setAssignedTo(event.target.value)}
              placeholder="e.g. Shayan"
              className={fieldClass}
            />
          </label>
        </div>
        <div className="flex flex-col sm:flex-row gap-md">
          <label className="flex flex-col gap-xs sm:w-[140px]">
            <span className="font-label text-label-md text-light-on-surface">
              Linked to (optional)
            </span>
            <select
              value={entityType}
              onChange={(event) => {
                setEntityType(event.target.value as EntityType | '');
                setEntityId('');
              }}
              className={fieldClass}
            >
              {ENTITY_TYPES_UI.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </select>
          </label>
          {entityType && (
            <label className="flex flex-col gap-xs flex-1 min-w-0">
              <span className="font-label text-label-md text-light-on-surface">Record</span>
              <select
                value={entityId}
                onChange={(event) => setEntityId(event.target.value)}
                className={fieldClass}
              >
                <option value="">Choose a record…</option>
                {recordOptions.map((option) => (
                  <option key={option.id} value={option.id}>
                    {option.name}
                  </option>
                ))}
              </select>
            </label>
          )}
        </div>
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
          <button
            type="submit"
            disabled={pending || !subject.trim()}
            className={primaryButtonClass}
          >
            {pending ? 'Creating…' : 'Create task'}
          </button>
        </div>
      </form>
    </Modal>
  );
}
