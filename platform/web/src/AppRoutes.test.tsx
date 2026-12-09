import { render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, useLocation } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';

import { AppRoutes } from './App';

vi.mock('react-oidc-context', () => ({ useAuth: () => ({ user: undefined }) }));

function CurrentPath() {
  return <span data-testid="path">{useLocation().pathname}</span>;
}

describe('AppRoutes', () => {
  // The sign-in callback restores the deep link itself; a redirect from here
  // would race it and win, dropping every registration link on the dashboard.
  it('does not redirect away from the sign-in callback', () => {
    render(
      <MemoryRouter initialEntries={['/callback?code=x&state=y']}>
        <AppRoutes />
        <CurrentPath />
      </MemoryRouter>,
    );
    expect(screen.getByText('Signing in...')).toBeInTheDocument();
    expect(screen.getByTestId('path')).toHaveTextContent('/callback');
  });

  it('still sends unknown paths to the dashboard', () => {
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={['/no-such-page']}>
          <AppRoutes />
          <CurrentPath />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(screen.getByTestId('path')).toHaveTextContent(/^\/$/);
  });
});
