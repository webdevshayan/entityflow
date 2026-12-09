'use client';

import { useCallback, useEffect, useState, type FormEvent } from 'react';

import {
  createTask,
  listTasks,
  TASK_TYPES,
  updateTask,
  type EntityType,
  type Task,
  type TaskType,
} from '@/lib/crm';

import { fieldClass, primaryButtonClass } from '@/components/Modal';
import { Icon } from '@/components/icons';

/**
 * The per-entity activity feed: the tenant's tasks filed against one entity
 * (entity_type + entity_id), newest first, with an inline composer for new
 * call/email/note activities and one-tap completion. Backed by
 * GET /api/tasks?entity_type=...&entity_id=... and POST /api/tasks.
 */
export function ActivityFeed({
  entityType,
  entityId,
}: {
  entityType: EntityType;
  entityId: string;
}) {
  const [tasks, setTasks] = useState<Task[]>([]);
  const [status, setStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [type, setType] = useState<TaskType>('call');
  const [subject, setSubject] = useState('');
  const [dueDate, setDueDate] = useState('');
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      const envelope = await listTasks({ entity_type: entityType, entity_id: entityId });
      setTasks(envelope.data);
      setStatus('ready');
    } catch {
      setStatus('error');
    }
  }, [entityType, entityId]);

  useEffect(() => {
    void load();
  }, [load]);

  const addActivity = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const trimmed = subject.trim();
    if (!trimmed || pending) {
      return;
    }
    setPending(true);
    setError('');
    try {
      const created = await createTask({
        type,
        subject: trimmed,
        due_date: dueDate || undefined,
        entity_type: entityType,
        entity_id: entityId,
      });
      setTasks((prev) => [created, ...prev]);
      setSubject('');
      setDueDate('');
    } catch {
      setError('Could not log the activity — please retry.');
    } finally {
      setPending(false);
    }
  };

  const toggleDone = async (task: Task) => {
    const nextStatus = task.status === 'done' ? 'open' : 'done';
    try {
      const updated = await updateTask(task.id, { status: nextStatus });
      setTasks((prev) => prev.map((row) => (row.id === task.id ? updated : row)));
    } catch {
      setError('Could not update the activity — please retry.');
    }
  };

  if (status === 'loading') {
    return (
      <div role="status" aria-live="polite" className="flex flex-col gap-sm">
        <span className="sr-only">Loading activity</span>
        <div
          className="h-6 w-2/3 bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
        <div
          className="h-6 w-1/2 bg-light-surface-container rounded-sm animate-pulse"
          aria-hidden
        />
      </div>
    );
  }
  if (status === 'error') {
    return (
      <p role="alert" className="font-body text-body-sm text-error">
        The activity feed could not be loaded — please retry.
      </p>
    );
  }

  return (
    <section aria-label="Activity feed" className="flex flex-col gap-md">
      <form
        onSubmit={addActivity}
        className="flex flex-col gap-sm bg-light-surface border border-light-outline rounded p-md"
      >
        <div className="flex flex-col sm:flex-row gap-sm">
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
              value={subject}
              onChange={(event) => setSubject(event.target.value)}
              placeholder="What happened or what is next?"
              className={fieldClass}
            />
          </label>
        </div>
        <div className="flex flex-col sm:flex-row gap-sm sm:items-end">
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
          <button
            type="submit"
            disabled={pending || !subject.trim()}
            className={primaryButtonClass}
          >
            {pending ? 'Logging…' : 'Log activity'}
          </button>
        </div>
        {error && (
          <p role="alert" className="font-body text-body-sm text-error">
            {error}
          </p>
        )}
      </form>

      {tasks.length === 0 ? (
        <p className="font-body text-body-md text-light-on-surface-variant">
          No activities yet — log the first call, email, or note above.
        </p>
      ) : (
        <ul className="flex flex-col gap-sm">
          {tasks.map((task) => (
            <li
              key={task.id}
              className="flex flex-col sm:flex-row sm:items-center justify-between gap-sm bg-light-surface border border-light-outline rounded px-md py-sm"
            >
              <div className="flex items-start gap-sm min-w-0">
                <button
                  type="button"
                  aria-label={
                    task.status === 'done' ? `Reopen ${task.subject}` : `Mark ${task.subject} done`
                  }
                  onClick={() => void toggleDone(task)}
                  className="mt-[2px] shrink-0 text-light-on-surface-variant hover:text-light-on-surface transition-colors duration-state-change"
                >
                  <Icon
                    name={task.status === 'done' ? 'check_circle' : 'progress_activity'}
                    className={`w-[18px] h-[18px] ${task.status === 'done' ? 'text-success' : ''}`}
                  />
                </button>
                <div className="min-w-0">
                  <p
                    className={`font-body text-body-md text-light-on-surface break-words ${
                      task.status === 'done' ? 'line-through text-light-on-surface-variant' : ''
                    }`}
                  >
                    <span className="font-label text-label-md text-light-on-surface-variant mr-sm uppercase">
                      {task.type}
                    </span>
                    {task.subject}
                  </p>
                  <p className="font-body text-body-sm text-light-on-surface-variant">
                    {task.due_date ? `Due ${task.due_date}` : 'No due date'}
                    {task.assigned_to ? ` · ${task.assigned_to}` : ''}
                  </p>
                </div>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/**
 * Compact read-only feed used on the tasks page's entity column — the same
 * wire contract, just the rows.
 */
export function ActivityRows({ tasks }: { tasks: Task[] }) {
  return (
    <ul className="flex flex-col divide-y divide-light-outline">
      {tasks.map((task) => (
        <li key={task.id} className="flex items-center justify-between gap-sm py-sm">
          <span className="font-body text-body-md text-light-on-surface truncate">
            <span className="font-label text-label-md text-light-on-surface-variant mr-sm uppercase">
              {task.type}
            </span>
            {task.subject}
          </span>
          <span
            className={`shrink-0 inline-flex items-center px-sm py-xs rounded-full font-label text-label-md ${
              task.status === 'done'
                ? 'bg-success-container text-on-success-container'
                : 'bg-light-surface-container text-light-on-surface'
            }`}
          >
            {task.status}
          </span>
        </li>
      ))}
    </ul>
  );
}
