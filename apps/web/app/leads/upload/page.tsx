import type { Metadata } from 'next';

import { CsvUpload } from '@/components/CsvUpload';

export const metadata: Metadata = {
  title: 'Upload Leads — EntityFlow',
  description: 'Import a leads CSV and deduplicate it into the workspace.',
};

/**
 * The upload surface (issue #42, `entityflow_upload_leads`): a centered
 * elevated card on the canvas — focused task screen, no app chrome.
 */
export default function UploadPage() {
  return (
    <main className="min-h-screen flex flex-col items-center justify-center p-lg">
      <article className="w-full max-w-[600px] bg-light-surface border border-light-outline rounded p-xl shadow-[0_1px_2px_rgba(0,0,0,0.04)] flex flex-col gap-lg">
        <header className="flex flex-col gap-xs">
          <h1 className="font-headline text-headline-lg text-light-on-surface">Upload Leads</h1>
          <p className="font-body text-body-md text-light-on-surface-variant">
            Upload a CSV to automatically resolve entities and deduplicate records.
          </p>
        </header>

        <CsvUpload />
      </article>
    </main>
  );
}
