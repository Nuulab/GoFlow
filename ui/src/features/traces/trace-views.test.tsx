// The trace views beyond the explorer: search, critical path, errors and
// export on the trace page; the model-call inspector; the duration histogram
// and paging of the list; and the traces shown inline on record pages.
import { render, screen, waitFor, within } from '@testing-library/react';
import { createMemoryRouter, RouterProvider } from 'react-router';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createWorld, orderTrace } from '../../../mock/fixtures';
import { createQueryClient, Providers } from '@/app/providers';
import { RecentCalls } from '@/features/gateway/recent-calls';
import { installFetch } from '@/test/mock-fetch';
import { renderApp } from '@/test/render-app';

afterEach(() => vi.unstubAllGlobals());

const failingTrace = (world: ReturnType<typeof createWorld>) => [...world.traces.entries()].find(([, s]) => s.some((x) => x.kind === 'tool' && x.status === 'error'))!;

describe('trace page', () => {
  it('searches inside the trace, steps through matches and keeps the search in the URL', async () => {
    const { world } = installFetch();
    const [id, spans] = failingTrace(world);
    const { router } = renderApp(`/traces/${id}`);
    const grid = await screen.findByRole('treegrid');
    await userEvent.type(screen.getByRole('textbox', { name: /Search spans in this trace/ }), 'provider:anthropic');
    await waitFor(() => expect(router.state.location.search).toContain('q=provider'));
    expect(await screen.findByText('1 match')).toBeInTheDocument();
    expect(within(grid).getAllByRole('row').filter((r) => r.getAttribute('data-match')).length).toBe(1);
    await userEvent.click(screen.getByRole('button', { name: /Next match/ }));
    const llm = spans.find((s) => s.attrs?.provider === 'anthropic')!;
    await waitFor(() => expect(router.state.location.search).toContain(`span=${llm.span_id}`));
    expect(screen.getByText('1 of 1')).toBeInTheDocument();
  });

  it('highlights the critical path and walks errors both ways', async () => {
    const { world } = installFetch();
    const [id, spans] = failingTrace(world);
    const { router } = renderApp(`/traces/${id}`);
    const grid = await screen.findByRole('treegrid');
    const toggle = screen.getByRole('button', { name: /Critical path/ });
    await userEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-pressed', 'true');
    await waitFor(() => expect(router.state.location.search).toContain('critical=1'));
    const onPath = within(grid)
      .getAllByRole('row')
      .filter((r) => r.getAttribute('data-critical'));
    expect(onPath.length).toBeGreaterThan(2);
    expect(onPath[0]).toHaveAccessibleName(/on the critical path/);

    const errorIds = spans.filter((s) => s.status === 'error').map((s) => s.span_id);
    await userEvent.click(screen.getByRole('button', { name: /Next error/ }));
    await waitFor(() => expect(errorIds.some((e) => router.state.location.search.includes(e))).toBe(true));
    const first = new URLSearchParams(router.state.location.search).get('span');
    await userEvent.click(screen.getByRole('button', { name: 'Previous error' }));
    await waitFor(() => expect(new URLSearchParams(router.state.location.search).get('span')).not.toBe(first));
  });

  it('exports the trace as OTLP JSON', async () => {
    const { world, calls } = installFetch();
    const [id] = failingTrace(world);
    const created: Blob[] = [];
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: (b: Blob) => (created.push(b), 'blob:x'), revokeObjectURL: () => {} }));
    renderApp(`/traces/${id}`);
    await screen.findByRole('treegrid');
    await userEvent.click(screen.getByRole('button', { name: /Share and export/ }));
    await userEvent.click(await screen.findByRole('menuitem', { name: /Download OTLP JSON/ }));
    await waitFor(() => expect(calls.some((c) => c.includes(`/api/traces/${id}?format=otlp`))).toBe(true));
    await waitFor(() => expect(created).toHaveLength(1));
    const text = await new Promise<string>((resolve) => {
      const r = new FileReader();
      r.onload = () => resolve(String(r.result));
      r.readAsText(created[0]!);
    });
    const body = JSON.parse(text) as { resourceSpans: unknown[] };
    expect(body.resourceSpans).toHaveLength(1);
    expect(click).toHaveBeenCalled();
    click.mockRestore();
  });

  it('shows a model call: usage, the failover chain, the prompt as messages, and redacted secrets', async () => {
    const { world } = installFetch();
    const [id, spans] = failingTrace(world);
    const failed = spans.find((s) => s.kind === 'llm' && s.status === 'error')!;
    const { router } = renderApp(`/traces/${id}?span=${failed.span_id}`);
    const inspector = await screen.findByRole('complementary', { name: `Span ${failed.name}` });
    expect(within(inspector).getByRole('heading', { name: 'Model call' })).toBeInTheDocument();
    const chain = within(inspector).getByRole('list', { name: 'Gateway attempts' });
    expect(within(chain).getAllByRole('button')).toHaveLength(2);
    expect(within(inspector).getByText('Provider cooling down after this failure')).toBeInTheDocument();
    const prompt = within(inspector).getByRole('list', { name: 'Prompt messages' });
    expect(within(prompt).getByText('system')).toBeInTheDocument();
    expect(within(prompt).getByText(/Reserve 2 units/)).toBeInTheDocument();
    // Following the chain selects the attempt that succeeded.
    await userEvent.click(within(chain).getAllByRole('button')[1]!);
    const ok = spans.find((s) => s.kind === 'llm' && s.attrs?.attempt === 2)!;
    await waitFor(() => expect(router.state.location.search).toContain(ok.span_id));
    const next = await screen.findByRole('complementary', { name: `Span ${ok.name}` });
    expect(within(next).getByText(/812 in · 96 out/)).toBeInTheDocument();
    expect(within(next).getByText('$0.0073')).toBeInTheDocument();
    expect(within(next).getByText(/traceparent/)).toBeInTheDocument();

    const tool = spans.find((s) => s.kind === 'tool')!;
    await userEvent.click(within(screen.getByRole('treegrid')).getByRole('row', { name: /^inventory\.reserve,/ }));
    await waitFor(() => expect(router.state.location.search).toContain(tool.span_id));
    const toolPanel = await screen.findByRole('complementary', { name: 'Span inventory.reserve' });
    expect(within(toolPanel).getByText('[redacted]')).toBeInTheDocument();
  });
});

describe('trace list', () => {
  it('shows the duration distribution and filters by a bucket', async () => {
    const { calls } = installFetch();
    const { router } = renderApp('/traces');
    await screen.findByRole('table', { name: 'Traces' });
    const group = screen.getByRole('group', { name: /Duration of \d+ finished traces/ });
    const bars = within(group).getAllByRole('button');
    expect(bars.length).toBeGreaterThanOrEqual(5);
    const full = bars.find((b) => !/: 0 traces/.test(b.getAttribute('aria-label') ?? ''))!;
    await userEvent.click(full);
    await waitFor(() => expect(router.state.location.search).toMatch(/min=|max=/));
    await waitFor(() => expect(calls.some((c) => /min_duration=|max_duration=/.test(c))).toBe(true));
    await userEvent.click(screen.getByRole('button', { name: /Remove this filter/ }));
    await waitFor(() => expect(router.state.location.search).not.toMatch(/min=|max=/));
  });

  it('pages through older traces with the server cursor', async () => {
    const world = createWorld();
    for (let i = 0; i < 130; i++) {
      const spans = orderTrace(Date.now() - (200 + i) * 60_000, { jobId: `old-${i}`, runId: `old-run-${i}` });
      world.traces.set(spans[0]!.trace_id, spans);
    }
    const { calls } = installFetch({}, world);
    renderApp('/traces?window=all');
    const table = await screen.findByRole('table', { name: 'Traces' });
    expect(within(table).getAllByRole('row')).toHaveLength(101);
    await userEvent.click(screen.getByRole('button', { name: 'Load older traces' }));
    await waitFor(() => expect(within(table).getAllByRole('row').length).toBeGreaterThan(101));
    expect(calls.some((c) => c.includes('before='))).toBe(true);
    expect(screen.queryByRole('button', { name: 'Load older traces' })).not.toBeInTheDocument();
  });
});

describe('traces on record pages', () => {
  it('shows a workflow run as a step timeline with waits, retries and errors', async () => {
    const { world } = installFetch();
    const failed = world.workflows.find((w) => w.status === 'failed')!;
    renderApp(`/workflows/${failed.id}`);
    const steps = await screen.findByRole('list', { name: 'Steps' });
    const rows = within(steps).getAllByRole('button', { expanded: false }).concat(within(steps).queryAllByRole('button', { expanded: true }));
    expect(rows.map((r) => r.getAttribute('aria-label')?.split(':')[0]).sort()).toEqual(['approve', 'reserve', 'validate']);
    expect(within(steps).getByRole('button', { name: /^approve: Ok, .*waited/ })).toBeInTheDocument();
    // The failed step opens by itself, with its error and retries.
    const reserve = within(steps).getByRole('button', { name: /^reserve: Error.*1 retry/ });
    expect(reserve).toHaveAttribute('aria-expanded', 'true');
    expect(within(steps).getAllByText(/503 Service Unavailable/).length).toBeGreaterThan(0);
    expect(within(steps).getByText('Inside this step')).toBeInTheDocument();
    await userEvent.click(within(steps).getByRole('button', { name: /^validate:/ }));
    expect(within(steps).getByRole('button', { name: /^validate:/ })).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getAllByRole('link', { name: /Open trace/ }).length).toBeGreaterThan(0);
  });

  it('shows the trace of a job inline, linking each span to the full trace', async () => {
    const { world, calls } = installFetch();
    const job = world.jobs.find((j) => j.status === 'failed')!;
    renderApp(`/queues/jobs/${job.id}`);
    const list = await screen.findByRole('list', { name: 'Spans of the job trace' });
    expect(calls.some((c) => c.includes(`attr=job_id%3A${job.id}`))).toBe(true);
    const links = within(list).getAllByRole('link');
    expect(links.length).toBeGreaterThan(3);
    expect(links[0]!.getAttribute('href')).toMatch(/^\/console\/traces\/[0-9a-f]+\?span=/);
    // Errors are never hidden by the row limit.
    expect(within(list).getByRole('link', { name: /^inventory\.reserve, Tool, Error/ })).toBeInTheDocument();
  });

  it('lists an agent’s recent runs from its spans and shows the selected run', async () => {
    const { calls } = installFetch();
    renderApp('/agents/inventory-agent');
    const runs = await screen.findByRole('list', { name: 'Recent runs' });
    expect(calls.some((c) => c.startsWith('GET /api/traces/spans') && c.includes('kind=agent') && c.includes('agent_id%3Ainventory-agent'))).toBe(true);
    expect(within(runs).getAllByRole('button').length).toBeGreaterThan(5);
    expect(await screen.findByRole('list', { name: 'Spans of the selected run' })).toBeInTheDocument();
  });

  it('lists recent model calls (the gateway page section) with failovers', async () => {
    installFetch();
    // The gateway route is lazy (charts); render its section directly.
    const router = createMemoryRouter([{ path: '/gateway', element: <RecentCalls /> }], { initialEntries: ['/gateway'] });
    render(
      <Providers client={createQueryClient()}>
        <RouterProvider router={router} />
      </Providers>,
    );
    const table = await screen.findByRole('table', { name: 'Recent model calls' });
    expect(within(table).getAllByRole('row').length).toBeGreaterThan(5);
    expect(within(table).getAllByRole('row', { name: /^anthropic\/claude-sonnet, ok/ }).length).toBeGreaterThan(0);
    await userEvent.click(screen.getByRole('radio', { name: 'Failed' }));
    await waitFor(() => {
      const rows = within(screen.getByRole('table', { name: 'Recent model calls' })).getAllByRole('row').slice(1);
      expect(rows.length).toBeGreaterThan(0);
      expect(rows.every((r) => /, error,/.test(r.getAttribute('aria-label') ?? ''))).toBe(true);
    });
  });

  it('says when tracing is off instead of failing', async () => {
    installFetch({ tracesMounted: false });
    const world = createWorld();
    renderApp(`/workflows/${world.workflows[1]!.id}`);
    expect(await screen.findByText(/tracing is not enabled on this server/)).toBeInTheDocument();
  });
});
