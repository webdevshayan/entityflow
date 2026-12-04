'use client';

import { useCallback, useRef, useState, type DragEvent, type KeyboardEvent } from 'react';

import { LeadsUploadError, uploadLeadsCsv, type UploadReport } from '@/lib/leadsUpload';

type UploadPhase = 'idle' | 'rejected' | 'uploading' | 'done' | 'error';

interface Selection {
  file: File;
  label: string;
}

function isCsv(file: File): boolean {
  return file.name.toLowerCase().endsWith('.csv');
}

/**
 * The upload drop zone (issue #7), redesigned to the
 * `entityflow_upload_leads` Stitch surface (issue #42): a dashed 2px drop
 * zone with the design's copy, an alert for rejected files, and a processing
 * queue listing the in-flight/finished import. The behavioral contract is
 * unchanged: POST /api/leads/upload (multipart, "file" part), server
 * validation messages (413/422) surfaced verbatim, network failures offer
 * Retry.
 */
export function CsvUpload() {
  const [phase, setPhase] = useState<UploadPhase>('idle');
  const [selection, setSelection] = useState<Selection | null>(null);
  const [message, setMessage] = useState('');
  const [report, setReport] = useState<UploadReport | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);

  const upload = useCallback(async (file: File) => {
    setPhase('uploading');
    setReport(null);
    setMessage('');
    try {
      const result = await uploadLeadsCsv(file);
      setReport(result);
      setPhase('done');
    } catch (err) {
      setMessage(
        err instanceof LeadsUploadError
          ? err.message
          : 'Something went wrong while uploading. Check your connection and try again.',
      );
      setPhase('error');
    }
  }, []);

  const acceptFiles = useCallback(
    (files: FileList | null) => {
      const file = files?.[0];
      if (!file || phase === 'uploading') {
        return;
      }
      setSelection({ file, label: `${file.name} · ${file.size} bytes` });
      if (!isCsv(file)) {
        setMessage('Only .csv files are accepted. Export your sheet as CSV and drop it again.');
        setPhase('rejected');
        setReport(null);
        return;
      }
      void upload(file);
    },
    [phase, upload],
  );

  const onDrop = (event: DragEvent<HTMLButtonElement>) => {
    event.preventDefault();
    acceptFiles(event.dataTransfer?.files ?? null);
  };

  const openPicker = () => {
    inputRef.current?.click();
  };

  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      openPicker();
    }
  };

  const uploading = phase === 'uploading';
  const busy = uploading || phase === 'done';

  return (
    <section className="flex flex-col gap-md">
      <div className="flex flex-col gap-sm">
        <button
          type="button"
          aria-label="Upload CSV"
          disabled={uploading}
          onClick={openPicker}
          onKeyDown={onKeyDown}
          onDragOver={(event) => event.preventDefault()}
          onDrop={onDrop}
          className="min-h-[200px] w-full rounded border-2 border-dashed border-light-outline bg-light-background flex flex-col items-center justify-center gap-sm p-lg text-center cursor-pointer hover:border-light-primary transition-colors duration-state-change disabled:cursor-progress"
        >
          <span
            className="material-symbols-outlined text-[24px] text-light-on-surface-variant"
            aria-hidden="true"
          >
            upload_file
          </span>
          <span className="font-label text-label-lg text-light-on-surface">
            Drag and drop your CSV here, or click to browse.
          </span>
          <span className="font-body text-body-sm text-light-on-surface-variant">
            UTF-8 encoded .csv files up to 5 MB
          </span>
        </button>
        <input
          ref={inputRef}
          type="file"
          accept=".csv,text/csv"
          hidden
          onChange={(event) => {
            acceptFiles(event.target.files);
            event.target.value = '';
          }}
        />

        {phase === 'rejected' && (
          <p className="font-body text-body-sm text-error" role="alert">
            {message}
          </p>
        )}
      </div>

      {busy && selection && (
        <section
          aria-label="Processing queue"
          className="flex flex-col gap-md pt-sm border-t border-light-outline"
        >
          <div className="flex flex-col gap-sm">
            <div className="flex items-center justify-between">
              <span className="font-label text-label-md text-light-on-surface">
                Resolving entities...
              </span>
              {report && (
                <span className="font-label text-label-md text-light-on-surface-variant tabular-nums">
                  100%
                </span>
              )}
            </div>
            <div style={{ height: 2 }} className="w-full bg-light-outline overflow-hidden">
              <div
                className={`h-full bg-light-primary transition-all duration-surface-enter ${report ? 'w-full' : 'w-[40%]'}`}
              />
            </div>
          </div>

          <ul className="flex flex-col divide-y divide-light-outline border border-light-outline rounded-sm">
            <li className="flex items-center justify-between px-md py-sm bg-light-surface">
              <div className="flex items-center gap-sm">
                {uploading ? (
                  <span
                    className="material-symbols-outlined text-[18px] text-light-primary animate-spin"
                    aria-hidden="true"
                  >
                    progress_activity
                  </span>
                ) : (
                  <span
                    className="material-symbols-outlined text-[18px] text-success"
                    aria-hidden="true"
                  >
                    check_circle
                  </span>
                )}
                <span className="font-body text-body-md text-light-on-surface">
                  {selection.label}
                </span>
              </div>
              {uploading && (
                <span
                  role="status"
                  className="font-label text-label-md text-light-on-surface-variant"
                >
                  Uploading…
                </span>
              )}
              {phase === 'done' && report && (
                <span className="font-label text-label-md text-success">
                  Imported {report.imported}. Skipped {report.skipped.length}.
                </span>
              )}
            </li>
          </ul>
        </section>
      )}

      {selection && !busy && phase !== 'rejected' && (
        <p className="font-body text-body-sm text-light-on-surface-variant">{selection.label}</p>
      )}

      {phase === 'error' && (
        <div
          className="bg-error-container text-on-error-container border border-light-outline rounded p-md flex flex-col gap-sm"
          role="alert"
        >
          <p className="font-body text-body-sm">{message}</p>
          <button
            type="button"
            onClick={() => selection && void upload(selection.file)}
            className="self-start inline-flex items-center justify-center gap-sm h-[32px] px-md rounded-sm border border-light-outline bg-light-surface text-light-on-surface font-label text-label-md hover:bg-light-surface-container transition-colors duration-state-change"
          >
            Retry upload
          </button>
        </div>
      )}
    </section>
  );
}
