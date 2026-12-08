// @vitest-environment happy-dom
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { MockAdapter, SAMPLE_WORKFLOW } from '../index';
import type { WorkflowEditorElement } from '../elements';

beforeAll(async () => {
  await import('../elements');
});

const settle = () => new Promise((r) => setTimeout(r, 30));

function mount<T extends HTMLElement>(html: string): T {
  const host = document.createElement('div');
  host.innerHTML = html;
  document.body.appendChild(host);
  return host.firstElementChild as T;
}

describe('<goflow-workflow-editor>', () => {
  it('renders a workflow on the canvas with accessible nodes', async () => {
    const el = mount<WorkflowEditorElement>('<goflow-workflow-editor></goflow-workflow-editor>');
    el.adapter = new MockAdapter({ seed: false });
    el.workflow = JSON.parse(JSON.stringify(SAMPLE_WORKFLOW));
    await vi.waitFor(() => expect(el.shadowRoot!.querySelectorAll('.node').length).toBe(SAMPLE_WORKFLOW.nodes.length + 1));
    const root = el.shadowRoot!;
    const welcome = root.querySelector('.node[data-id="welcome"]')!;
    expect(welcome.getAttribute('role')).toBe('button');
    expect(welcome.getAttribute('aria-label')).toContain('Send welcome email');
    expect(root.querySelector('[role="application"]')).toBeTruthy();
    // Yes / No labels on the branch edges.
    expect([...root.querySelectorAll('.edge-label')].map((e) => e.textContent).sort()).toEqual(['No', 'Yes']);
    // Palette lists logic and the demo actions grouped by category.
    const groups = [...root.querySelectorAll('.palette h3')].map((h) => h.textContent);
    expect(groups).toContain('Logic');
    expect(groups).toContain('Messaging');
  });

  it('selects a node, opens the inspector and supports undo', async () => {
    const el = mount<WorkflowEditorElement>('<goflow-workflow-editor autosave="false"></goflow-workflow-editor>');
    el.adapter = new MockAdapter({ seed: false });
    el.workflow = JSON.parse(JSON.stringify(SAMPLE_WORKFLOW));
    await vi.waitFor(() => expect(el.store).toBeTruthy());
    const changes: unknown[] = [];
    el.addEventListener('goflow-change', (e) => changes.push((e as CustomEvent).detail));
    el.store!.select({ kind: 'node', id: 'welcome' });
    await settle();
    const inspector = el.shadowRoot!.querySelector('.inspector');
    expect(inspector?.getAttribute('aria-label')).toBe('Edit Send welcome email');
    expect(inspector!.querySelector('label.field-label')?.textContent).toContain('To');
    el.store!.deleteNode('welcome');
    await settle();
    expect(el.shadowRoot!.querySelector('.node[data-id="welcome"]')).toBeNull();
    expect(el.dirty).toBe(true);
    expect(changes.length).toBeGreaterThan(0);
    el.undo();
    await settle();
    expect(el.shadowRoot!.querySelector('.node[data-id="welcome"]')).toBeTruthy();
  });

  it('shows validation badges and the problems count', async () => {
    const el = mount<WorkflowEditorElement>('<goflow-workflow-editor></goflow-workflow-editor>');
    el.adapter = new MockAdapter({ seed: false });
    const def = JSON.parse(JSON.stringify(SAMPLE_WORKFLOW));
    def.nodes[0].inputs = {};
    el.workflow = def;
    await vi.waitFor(() => expect(el.shadowRoot!.querySelector('.node[data-id="welcome"] .badge')).toBeTruthy());
    expect(el.shadowRoot!.querySelector('.issues-btn')?.textContent).toMatch(/2\s*errors/);
  });

  it('autosaves new workflows through the adapter and emits goflow-save', async () => {
    const adapter = new MockAdapter({ seed: false });
    const el = mount<WorkflowEditorElement>('<goflow-workflow-editor></goflow-workflow-editor>');
    el.adapter = adapter;
    await vi.waitFor(() => expect(el.store).toBeTruthy());
    const saved = new Promise((r) => el.addEventListener('goflow-save', (e) => r((e as CustomEvent).detail)));
    el.store!.setName('Created from the editor');
    const detail: any = await saved;
    expect(detail.workflow.id).toMatch(/^wf_/);
    expect((await adapter.listWorkflows()).map((w) => w.name)).toEqual(['Created from the editor']);
  }, 5000);
});

describe('<goflow-workflow-list> and <goflow-workflow-runs>', () => {
  it('lists workflows and run history from the mock', async () => {
    const list = mount<HTMLElement>('<goflow-workflow-list mock></goflow-workflow-list>');
    await vi.waitFor(() => expect(list.shadowRoot!.querySelectorAll('.wcard').length).toBe(2));
    const opened: unknown[] = [];
    list.addEventListener('goflow-open', (e) => opened.push((e as CustomEvent).detail.id));
    (list.shadowRoot!.querySelector('.wcard .open') as HTMLButtonElement).click();
    expect(opened).toHaveLength(1);

    const runs = mount<HTMLElement>('<goflow-workflow-runs mock></goflow-workflow-runs>');
    await vi.waitFor(() => expect(runs.shadowRoot!.querySelectorAll('.runitem').length).toBe(3));
    await vi.waitFor(() => expect(runs.shadowRoot!.querySelector('.rundetail .node.st-completed')).toBeTruthy());
  });
});

describe('initial workflow property', () => {
  it('applies a workflow set right after mounting with the mock attribute', async () => {
    const el = mount<WorkflowEditorElement>('<goflow-workflow-editor mock></goflow-workflow-editor>');
    el.workflow = JSON.parse(JSON.stringify(SAMPLE_WORKFLOW));
    await vi.waitFor(() => expect(el.shadowRoot!.querySelectorAll('.node').length).toBe(SAMPLE_WORKFLOW.nodes.length + 1));
  });
});
