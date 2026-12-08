import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { FakeEventSource } from '@/test/setup';
import { installFetch } from '@/test/mock-fetch';
import { renderApp } from '@/test/render-app';

afterEach(() => vi.unstubAllGlobals());

describe('traces explorer', () => {
  it('lists traces and filters by status through the URL', async () => {
    const { calls } = installFetch();
    const { router } = renderApp('/traces');
    const table = await screen.findByRole('table', { name: 'Traces' });
    expect(within(table).getAllByRole('row').length).toBeGreaterThan(10);
    await userEvent.click(screen.getByRole('radio', { name: 'Errors' }));
    await waitFor(() => expect(router.state.location.search).toContain('status=error'));
    await waitFor(() => expect(calls.some((c) => c.includes('status=error'))).toBe(true));
  });

  it('opens a trace as a waterfall and inspects the failing span with its record chain', async () => {
    const { world } = installFetch();
    const [id, spans] = [...world.traces.entries()].find(([, s]) => s.some((x) => x.kind === 'tool' && x.status === 'error'))!;
    const tool = spans.find((s) => s.name === 'inventory.reserve')!;
    const { router } = renderApp(`/traces/${id}`);
    const grid = await screen.findByRole('treegrid');
    expect(within(grid).getAllByRole('row').length).toBeGreaterThan(5);
    expect(screen.getByRole('heading', { level: 1, name: 'order.process' })).toBeInTheDocument();

    await userEvent.click(within(grid).getByRole('row', { name: /^inventory\.reserve,/ }));
    await waitFor(() => expect(router.state.location.search).toContain(`span=${tool.span_id}`));
    const inspector = await screen.findByRole('complementary', { name: 'Span inventory.reserve' });
    expect(within(inspector).getByText(/upstream inventory is overloaded/)).toBeInTheDocument();
    expect(within(inspector).getByText('Workflow run')).toBeInTheDocument();
    expect(within(inspector).getByRole('link', { name: 'inventory-agent' })).toHaveAttribute('href', '/console/agents/inventory-agent');
    expect(within(inspector).getAllByText('retry').length).toBe(2);
  });

  it('deep links to a span and steps to the next error with E', async () => {
    const { world } = installFetch();
    const [id, spans] = [...world.traces.entries()].find(([, s]) => s.some((x) => x.status === 'error'))!;
    const step = spans.find((s) => s.name === 'validate')!;
    const { router } = renderApp(`/traces/${id}?span=${step.span_id}`);
    expect(await screen.findByRole('complementary', { name: 'Span validate' })).toBeInTheDocument();
    await userEvent.keyboard('e');
    await waitFor(() => expect(router.state.location.search).not.toContain(step.span_id));
  });

  it('merges live span updates from the stream', async () => {
    const { world } = installFetch();
    const id = world.liveTraceId;
    renderApp(`/traces/${id}`);
    await screen.findByRole('treegrid');
    await waitFor(() => expect(FakeEventSource.instances.some((e) => e.url.includes(`trace_id=${id}`))).toBe(true));
    const es = FakeEventSource.instances.filter((e) => e.url.includes(id)).at(-1)!;
    const root = world.traces.get(id)!.find((s) => s.kind === 'agent')!;
    act(() => {
      es.onopen?.();
      es.emit({ trace_id: id, span_id: 'live-new', parent_id: root.span_id, name: 'live.lookup', kind: 'tool', status: 'ok', start: new Date().toISOString(), end: new Date().toISOString() });
    });
    expect(await screen.findByRole('row', { name: /^live\.lookup,/ })).toBeInTheDocument();
  });

  it('says how to enable tracing when /api/traces is not mounted', async () => {
    installFetch({ tracesMounted: false });
    renderApp('/traces');
    expect(await screen.findByText("Tracing isn't available on this server.")).toBeInTheDocument();
  });
});
