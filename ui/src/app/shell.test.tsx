import { version } from '../../package.json';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { installFetch } from '@/test/mock-fetch';
import { renderApp } from '@/test/render-app';

afterEach(() => vi.unstubAllGlobals());

describe('console shell', () => {
  it('renders the sidebar, the location path and Overview, with the auth-off warning', async () => {
    installFetch({ session: { mode: 'off', authenticated: true, password_configured: false } });
    renderApp('/');
    expect(await screen.findByRole('heading', { level: 1, name: 'Overview' })).toBeInTheDocument();
    expect(screen.getByText(`Console ${version}`)).toBeInTheDocument();
    const nav = screen.getByRole('navigation', { name: 'Main' });
    for (const name of ['Traces', 'Workflows', 'Queues', 'Automations', 'Agents', 'Tools', 'Gateway', 'Projects', 'Missions', 'Approvals', 'Settings']) {
      expect(within(nav).getByRole('link', { name: new RegExp(`^${name}`) })).toBeInTheDocument();
    }
    expect(within(nav).getByRole('link', { name: /^Overview/ })).toHaveAttribute('aria-current', 'page');
    expect(screen.getByText(/Console authentication is off/)).toBeInTheDocument();
    expect(await screen.findByText('Healthy')).toBeInTheDocument();
    await waitFor(() => expect(within(nav).getByLabelText('1 dead letters')).toBeInTheDocument());
  });

  it('asks for the password and signs in', async () => {
    installFetch({ session: { mode: 'password', authenticated: false, password_configured: true } });
    renderApp('/');
    const field = await screen.findByLabelText('Password');
    await userEvent.type(field, 'wrong');
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('That password is not right.');
    await userEvent.clear(field);
    await userEvent.type(field, 'right');
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'Overview' })).toBeInTheDocument();
  });

  it('shows the locked screen when no password is configured', async () => {
    installFetch({ session: { mode: 'password', authenticated: false, password_configured: false } });
    renderApp('/');
    expect(await screen.findByRole('heading', { name: 'The console is locked' })).toBeInTheDocument();
    expect(screen.getByText('GOFLOW_CONSOLE_PASSWORD')).toBeInTheDocument();
    expect(screen.queryByRole('navigation', { name: 'Main' })).not.toBeInTheDocument();
  });

  it('opens the command palette with the keyboard and navigates', async () => {
    installFetch();
    const { router } = renderApp('/');
    await screen.findByRole('heading', { level: 1, name: 'Overview' });
    await userEvent.keyboard('{Control>}k{/Control}');
    const input = await screen.findByPlaceholderText(/Search screens/);
    await userEvent.type(input, 'Gateway');
    await userEvent.keyboard('{Enter}');
    await waitFor(() => expect(router.state.location.pathname).toBe('/console/gateway'));
  });

  it('explains what to enable when the factory API is not mounted', async () => {
    installFetch({ factoryMounted: false });
    renderApp('/factory/missions');
    // Under load the first render of the factory screens can be slow.
    expect(await screen.findByText("The factory isn't available on this server.", undefined, { timeout: 10_000 })).toBeInTheDocument();
    expect(screen.getAllByText(/\/api\/factory\/v1/, { selector: 'code' }).length).toBeGreaterThan(0);
  }, 20_000);
});
