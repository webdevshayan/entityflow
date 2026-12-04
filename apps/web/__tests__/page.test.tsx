import { render } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import Home from '../app/page';

const redirectMock = vi.fn();

vi.mock('next/navigation', () => ({
  redirect: (path: string) => redirectMock(path),
}));

/**
 * The workspace entry point is the leads dashboard (issue #42 design:
 * `entityflow_leads_dashboard` is the app's home surface). `/` no longer
 * renders a placeholder — it sends the user straight to the workspace.
 */
describe('home page', () => {
  it('redirects to the leads workspace', () => {
    render(<Home />);

    expect(redirectMock).toHaveBeenCalledWith('/leads');
  });
});
