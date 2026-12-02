'use client';

import { useCallback, useRef, useState, type DragEvent, type KeyboardEvent } from 'react';

import { LeadsUploadError, uploadLeadsCsv, type UploadReport } from '@/lib/leadsUpload';

import styles from './CsvUpload.module.css';

type UploadPhase = 'idle' | 'rejected' | 'uploading' | 'done' | 'error';

interface Selection {
  file: File;
  label: string;
}

function isCsv(file: File): boolean {
  return file.name.toLowerCase().endsWith('.csv');
}

/**
 * Dashboard drop zone (issue #7): uploads a leads CSV via
 * POST /api/leads/upload with drag-and-drop or click-to-browse. Loading,
 * success and error states are all local; server validation messages
 * (413/422) are surfaced verbatim and network failures offer Retry.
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

  return (
    <section className={styles.section}>
      <h2>Import leads</h2>
      <button
        type="button"
        className={uploading ? `${styles.zone} ${styles.zoneBusy}` : styles.zone}
        aria-label="Upload CSV"
        disabled={uploading}
        onClick={openPicker}
        onKeyDown={onKeyDown}
        onDragOver={(event) => event.preventDefault()}
        onDrop={onDrop}
      >
        <span className={styles.zoneTitle}>Drag &amp; drop your CSV here</span>
        <span>or click to browse — the first column row must contain name and email.</span>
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

      {uploading && selection && (
        <p role="status" aria-live="polite">
          Uploading {selection.label}…
        </p>
      )}
      {selection && !uploading && <p className={styles.selection}>{selection.label}</p>}

      {phase === 'rejected' && (
        <p className={styles.alert} role="alert">
          {message}
        </p>
      )}

      {phase === 'done' && report && (
        <div className={styles.report} role="status">
          <p>
            Imported {report.imported} leads. Skipped {report.skipped.length} rows.
          </p>
        </div>
      )}

      {phase === 'error' && (
        <div className={styles.alert} role="alert">
          <p>{message}</p>
          <button type="button" onClick={() => selection && void upload(selection.file)}>
            Retry upload
          </button>
        </div>
      )}
    </section>
  );
}
