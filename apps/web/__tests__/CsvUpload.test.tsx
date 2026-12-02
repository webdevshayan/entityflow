import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { CsvUpload } from '@/components/CsvUpload';

/**
 * Test-first contract for issue #7 — Web CSV Upload UI (depends on #5, #6).
 * Pins the public behaviour of the dashboard drop zone against the
 * POST /api/leads/upload endpoint (issue #6):
 *   -> 201 {"imported":N,"skipped":[{"row":r,"reason":"..."}]}
 *   -> 413 {"error":"file_too_large"}
 *   -> 422 {"error":"missing_headers","missing":["email"]}
 * The tenant JWT travels from sessionStorage key `ef_jwt` as
 * `Authorization: Bearer <jwt>`; the file is the `file` part of a
 * multipart FormData body. Non-CSV files never reach the network.
 */

function csvFile(name = 'leads.csv'): File {
  return new File(['name,email\nA,a@x.com\n'], name, { type: 'text/csv' }); // 21 bytes
}

function okResponse(body: unknown) {
  return { ok: true, status: 201, json: async () => body };
}

function errorResponse(status: number, body: unknown) {
  return { ok: false, status, json: async () => body };
}

function dropZone() {
  return screen.getByRole('button', { name: /upload csv/i });
}

function drop(file: File) {
  fireEvent.drop(dropZone(), { dataTransfer: { files: [file] } });
}

describe('CsvUpload', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    sessionStorage.clear();
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('renders the drop zone with instructions and click-to-browse opens the file picker', () => {
    const clickSpy = vi.spyOn(HTMLInputElement.prototype, 'click').mockImplementation(() => {});

    render(<CsvUpload />);

    expect(dropZone()).toBeTruthy();
    expect(screen.getByText(/drag & drop/i)).toBeTruthy();

    fireEvent.click(dropZone());

    expect(clickSpy).toHaveBeenCalledTimes(1);
  });

  it('accepts a dropped CSV and renders its file name and size', async () => {
    fetchMock.mockResolvedValue(okResponse({ imported: 1, skipped: [] }));

    render(<CsvUpload />);
    drop(csvFile());

    expect(screen.getByText(/leads\.csv · 21 bytes/i)).toBeTruthy();
    await screen.findByText(/imported 1/i);
  });

  it('uploading sends POST /api/leads/upload with the file as multipart FormData and the tenant JWT', async () => {
    sessionStorage.setItem('ef_jwt', 'test-jwt-123');
    fetchMock.mockResolvedValue(okResponse({ imported: 1, skipped: [] }));

    render(<CsvUpload />);
    const file = csvFile();
    drop(file);
    await screen.findByText(/imported 1/i);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as unknown[] as [
      unknown,
      { method?: string; headers?: Record<string, string>; body?: unknown } | undefined,
    ];
    expect(String(url)).toContain('/api/leads/upload');
    expect(init?.method).toBe('POST');
    expect(init?.headers?.['Authorization']).toBe('Bearer test-jwt-123');
    expect(init?.body instanceof FormData).toBe(true);
    expect((init?.body as FormData).get('file')).toBe(file);
  });

  it('loading state: an upload announcement renders while the request is pending and the control is disabled', async () => {
    fetchMock.mockReturnValue(new Promise(() => {}));

    render(<CsvUpload />);
    drop(csvFile());

    expect(screen.getByRole('status')).toBeTruthy();
    expect(screen.getByText(/uploading/i)).toBeTruthy();
    expect((dropZone() as HTMLButtonElement).disabled).toBe(true);
  });

  it('success: renders the imported and skipped counts from the response', async () => {
    fetchMock.mockResolvedValue(
      okResponse({
        imported: 5,
        skipped: [
          { row: 3, reason: 'missing name' },
          { row: 7, reason: 'duplicate email' },
        ],
      }),
    );

    render(<CsvUpload />);
    drop(csvFile());

    expect(await screen.findByText(/imported 5/i)).toBeTruthy();
    expect(screen.getByText(/skipped 2/i)).toBeTruthy();
  });

  it('413 renders the size-cap message', async () => {
    fetchMock.mockResolvedValue(errorResponse(413, { error: 'file_too_large' }));

    render(<CsvUpload />);
    drop(csvFile());

    expect(await screen.findByText(/file exceeds 5 mb/i)).toBeTruthy();
  });

  it('422 surfaces the server header-validation message, not a generic failure', async () => {
    fetchMock.mockResolvedValue(
      errorResponse(422, { error: 'missing_headers', missing: ['email'] }),
    );

    render(<CsvUpload />);
    drop(csvFile());

    expect(await screen.findByText(/missing required column/i)).toBeTruthy();
    expect(screen.getByText(/email/i)).toBeTruthy();
  });

  it('network failure renders an error with Retry that re-uploads the same file; a new drop resets the old state', async () => {
    fetchMock.mockRejectedValueOnce(new Error('network down'));
    fetchMock.mockRejectedValueOnce(new Error('still down'));
    fetchMock.mockResolvedValueOnce(okResponse({ imported: 1, skipped: [] }));

    render(<CsvUpload />);
    drop(csvFile());

    expect(await screen.findByText(/something went wrong/i)).toBeTruthy();
    expect(screen.getByRole('button', { name: /retry/i })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /retry/i }));
    expect(await screen.findByText(/something went wrong/i)).toBeTruthy();
    expect(fetchMock).toHaveBeenCalledTimes(2);

    drop(csvFile('fresh.csv'));
    expect(await screen.findByText(/imported 1/i)).toBeTruthy();
    expect(screen.queryByText(/something went wrong/i)).toBeNull();
    expect(fetchMock).toHaveBeenCalledTimes(3);
    const [url] = fetchMock.mock.calls[2] as unknown[] as [unknown];
    expect(String(url)).toContain('/api/leads/upload');
  });

  it('non-CSV files are rejected client-side with a clear message and never hit the network', () => {
    render(<CsvUpload />);
    drop(new File(['hello'], 'notes.txt', { type: 'text/plain' }));

    expect(screen.getByText(/only \.csv files/i)).toBeTruthy();
    expect(fetchMock).not.toHaveBeenCalled();
  });
});
