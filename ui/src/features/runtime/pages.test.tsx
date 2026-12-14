import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, it, vi } from 'vitest';
import { installFetch } from '@/test/mock-fetch';
import { renderApp } from '@/test/render-app';

afterEach(() => vi.unstubAllGlobals());

it('waits for a scope before reading or writing memory', async () => {
  const { calls } = installFetch();
  renderApp('/memory');
  await userEvent.type(await screen.findByLabelText('User ID'), 'alex');
  expect(calls.some(path => path.includes('/memories'))).toBe(false);
  await userEvent.click(screen.getByRole('button', { name: 'Load memories' }));
  expect(await screen.findByText('No memories for alex.')).toBeInTheDocument();
  expect(calls).toContain('GET /api/memory/memories?user_id=alex&limit=100');
  await userEvent.type(screen.getByLabelText('New memory'), 'Prefers tea');
  await userEvent.click(screen.getByRole('button', { name: 'Save memory' }));
  await waitFor(() => expect(calls).toContain('POST /api/memory/memories'));
});

it('opens a coding session before accepting a prompt', async () => {
  installFetch();
  renderApp('/harness');
  expect(await screen.findByLabelText('Message')).toBeDisabled();
  await userEvent.click(screen.getByRole('button', {name:'New session'}));
  await waitFor(() => expect(screen.getByLabelText('Message')).toBeEnabled());
  await userEvent.type(screen.getByLabelText('Message'), 'Describe this project');
  await userEvent.click(screen.getByRole('button',{name:'Send'}));
  expect(await screen.findByText('Project summary')).toBeInTheDocument();
});

it('loads saved workspace turns', async () => {
  installFetch();
  renderApp('/workspace');
  await userEvent.click(await screen.findByRole('button', { name:'workspace-1' }));
  expect(await screen.findByText('Saved reply')).toBeInTheDocument();
});

it('explains how to enable the optional coding harness', async () => {
  installFetch({ harnessMounted: false });
  renderApp('/harness');
  expect(await screen.findByText('GOFLOW_HARNESS=1')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'New session' })).not.toBeInTheDocument();
});
