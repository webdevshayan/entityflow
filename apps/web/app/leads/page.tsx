import type { Metadata } from 'next';

import { CsvUpload } from '@/components/CsvUpload';
import { LeadsDashboard } from '@/components/LeadsDashboard';

export const metadata: Metadata = {
  title: 'Leads — EntityFlow',
  description: 'Paginated lead list with loading, empty and error states.',
};

export default function LeadsPage() {
  return (
    <main>
      <h1>Leads</h1>
      <LeadsDashboard />
      <CsvUpload />
    </main>
  );
}
