import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import Home from '../app/page';

describe('placeholder page', () => {
  it('renders the EntityFlow heading', () => {
    render(<Home />);

    expect(screen.getByRole('heading', { level: 1, name: /entityflow/i })).toBeTruthy();
  });
});
