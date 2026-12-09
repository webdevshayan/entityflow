'use client';

import { useCallback, useEffect, useState } from 'react';

import { fetchActivities, type Activity, type Envelope } from '@/lib/crm';

import { CrmEmpty, CrmError, CrmLoading, ListFooter } from '@/components/crm/states';
import { Icon } from '@/components/icons';

type Status = 'loading' | 'ready' | 'empty' | 'error';

const kindGlyph: Record<
  string,
  { icon: 'check_circle' | 'refresh' | 'add' | 'group'; tone: string }
> = {
  stage_change: { icon: 'refresh', tone: 'bg-primary-container text-on-primary-container' },
  task_done: { icon: 'check_circle', tone: 'bg-success-container text-on-success-container' },
  task_created: { icon: 'add', tone: 'bg-warning-container text-on-warning-container' },
  agent_run: { icon: 'group', tone: 'bg-light-surface-container text-light-on-surface' },
};

/**
 * Activities feed: the merged timeline of stage changes, completed tasks,
 * created follow-ups, and agent runs, straight from GET /api/activities.
 * Used on its own page and inside the entity detail pages.
 */
export function ActivitiesFeed({
  entityType,
  entityId,
}: {
  entityType?: string;
  entityId?: string;
}) {
  const [status, setStatus] = useState<Status>('loading');
  const [envelope, setEnvelope] = useState<Envelope<Activity> | null>(null);
  const [page, setPage] = useState(1);

  const load = useCallback(
    async (target: number) => {
      setStatus('loading');
      try {
        const result = await fetchActivities(target, 50);
        setPage(target);
        setEnvelope(result);
        setStatus(result.data.length === 0 && target === 1 ? 'empty' : 'ready');
      } catch {
        setStatus('error');
      }
    },
    // The entity-scoped endpoint rides the same envelope; when entity props
    // are present the list narrows to that entity's rows.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  useEffect(() => {
    void load(page);
  }, [load, page]);

  const rows = (envelope?.data ?? []).filter((activity) => {
    if (!entityId) {
      return true;
    }

    return activity.entity_id === entityId && (!entityType || activity.entity_type === entityType);
  });

  return (
    <div className="w-full bg-light-surface border border-light-outline rounded overflow-hidden">
      {status === 'loading' && <CrmLoading label="activity" />}
      {status === 'empty' && (
        <CrmEmpty
          message="No activity yet."
          hint="Stage moves, completed tasks, and agent runs land here."
        />
      )}
      {status === 'error' && (
        <CrmError
          message="The feed could not load — check your connection, then retry."
          onRetry={() => void load(page)}
        />
      )}
      {status === 'ready' && rows.length === 0 && (
        <CrmEmpty message="No activity for this entity yet." />
      )}
      {status === 'ready' && rows.length > 0 && (
        <>
          <ol className="divide-y divide-light-outline">
            {rows.map((activity) => {
              const glyph = kindGlyph[activity.kind] ?? {
                icon: 'group' as const,
                tone: 'bg-light-surface-container text-light-on-surface',
              };

              return (
                <li key={activity.id} className="flex items-start gap-sm px-md py-md">
                  <span
                    className={`inline-flex items-center justify-center w-[28px] h-[28px] rounded-full shrink-0 ${glyph.tone}`}
                  >
                    {glyph.icon === 'refresh' ? (
                      <IconSpin />
                    ) : (
                      <Icon name={glyph.icon} className="w-[14px] h-[14px]" />
                    )}
                  </span>
                  <div className="flex-1 min-w-0">
                    <p className="font-body text-body-md text-light-on-surface break-words">
                      {activity.message}
                    </p>
                    <p className="font-label text-label-md text-light-on-surface-variant mt-xs">
                      {activity.kind} · {formatWhen(activity.created_at)}
                    </p>
                  </div>
                </li>
              );
            })}
          </ol>
          {!entityId && (
            <ListFooter
              page={page}
              pageSize={envelope?.pageSize ?? 50}
              total={envelope?.total ?? 0}
              totalPages={envelope?.totalPages ?? 1}
              onNavigate={(target) => void load(target)}
            />
          )}
        </>
      )}
    </div>
  );
}

function IconSpin() {
  return (
    <span
      className="w-[14px] h-[14px] rounded-full border-2 border-current border-t-transparent animate-spin"
      aria-hidden="true"
    />
  );
}

/** formatWhen renders the feed timestamp as a short local string. */
function formatWhen(iso: string): string {
  const when = new Date(iso);
  if (Number.isNaN(when.getTime())) {
    return '';
  }

  return when.toLocaleString('en-US', {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  });
}
