import { redirect } from 'next/navigation';

/**
 * The workspace entry point is the leads dashboard (issue #42): `/` sends the
 * user straight to the workspace instead of rendering a placeholder.
 */
export default function Home() {
  redirect('/leads');
}
