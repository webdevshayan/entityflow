/**
 * Leads CSV upload client (issue #7).
 *
 * Contract (endpoint from issue #6):
 *   POST /api/leads/upload  (multipart FormData, file part: "file")
 *     -> 201 {"imported":N,"skipped":[{"row":r,"reason":"..."}]}
 *     -> 413 {"error":"file_too_large"}
 *     -> 422 {"error":"missing_headers","missing":["email"]} | {"error":"empty_file"}
 *
 * The tenant JWT travels on `Authorization: Bearer <jwt>` from sessionStorage
 * key `ef_jwt` (same trade-off as lib/leads.ts). Server validation messages
 * are turned into human text so the UI renders the real reason, never a
 * generic failure. Browser-only (client component effects/handlers).
 */
import { JWT_STORAGE_KEY } from '@/lib/leads';

export interface SkippedRow {
  row: number;
  reason: string;
}

export interface UploadReport {
  imported: number;
  skipped: SkippedRow[];
}

export class LeadsUploadError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'LeadsUploadError';
    this.status = status;
  }
}

interface ErrorBody {
  error?: string;
  missing?: string[];
}

/** Maps a non-2xx response body to the message the UI should show. */
export function messageFor(status: number, body: ErrorBody | null): string {
  if (status === 413) {
    return 'File exceeds 5 MB.';
  }
  if (status === 422) {
    if (body?.error === 'missing_headers') {
      return `Missing required column(s): ${(body.missing ?? []).join(', ')}`;
    }
    if (body?.error === 'empty_file') {
      return 'The file has no data rows.';
    }
    return 'That file could not be read as a CSV upload.';
  }
  return `Upload failed with status ${status}.`;
}

export async function uploadLeadsCsv(file: File): Promise<UploadReport> {
  const headers: Record<string, string> = {};
  const jwt = sessionStorage.getItem(JWT_STORAGE_KEY);
  if (jwt) {
    headers['Authorization'] = `Bearer ${jwt}`;
  }

  const body = new FormData();
  body.append('file', file);

  const res = await fetch('/api/leads/upload', { method: 'POST', headers, body });

  let payload: unknown = null;
  try {
    payload = await res.json();
  } catch {
    payload = null;
  }
  const detail = payload as ErrorBody | UploadReport | null;

  if (!res.ok) {
    throw new LeadsUploadError(res.status, messageFor(res.status, detail as ErrorBody | null));
  }

  return detail as UploadReport;
}
