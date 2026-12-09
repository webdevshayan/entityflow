import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import UploadPage from '@/app/leads/upload/page';

vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn(), refresh: vi.fn() }),
  usePathname: () => '/leads/upload',
}));

/**
 * Issue #42 — the upload surface follows the `entityflow_upload_leads` Stitch
 * design: a centered elevated card with the "Upload Leads" headline, the
 * dashed drop zone and the processing queue. The behavioral contract of the
 * drop zone itself stays pinned by CsvUpload.test.tsx.
 */
describe('upload leads page (issue #42)', () => {
  it('renders the design headline above the drop zone', () => {
    render(<UploadPage />);

    expect(screen.getByRole('heading', { name: /upload leads/i })).toBeTruthy();
    expect(screen.getByText(/upload a csv to automatically resolve entities/i)).toBeTruthy();
    expect(screen.getByRole('button', { name: /upload csv/i })).toBeTruthy();
  });
});
