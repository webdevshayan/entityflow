import type { Metadata } from 'next';
import type { ReactNode } from 'react';

import { inter } from './fonts';

import './globals.css';

export const metadata: Metadata = {
  title: 'EntityFlow',
  description: 'AI-powered CRM with entity resolution at its core. BYOK for all LLM features.',
};

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="en" className={inter.variable}>
      <body className="bg-light-background text-light-on-background font-body antialiased">
        {children}
      </body>
    </html>
  );
}
