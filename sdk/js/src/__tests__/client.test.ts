import { beforeEach, describe, expect, it, vi } from 'vitest';

// Mock WebSocket
const MockWebSocket = vi.fn(() => ({
  readyState: 1, // OPEN
  send: vi.fn(),
  close: vi.fn(),
  onopen: null as any,
  onclose: null as any,
  onerror: null as any,
  onmessage: null as any,
}));

// @ts-ignore
global.WebSocket = MockWebSocket;

// Mock fetch
global.fetch = vi.fn();

import GoFlowClient, {
    AIController,
    AgentController,
    ChannelController,
    ConnectController,
    DLQController,
    EventsController,
    GatewayController,
    QueueController,
    SettingsController,
    WorkflowController,
    WorkspaceController,
    cosineSimilarity,
} from '../index';

describe('GoFlowClient', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  describe('Configuration', () => {
    it('should accept string config', () => {
      const client = new GoFlowClient('http://localhost:8080');
      expect(client['config'].baseUrl).toBe('http://localhost:8080');
    });

    it('should accept object config', () => {
      const client = new GoFlowClient({
        baseUrl: 'http://localhost:8080',
        autoConnect: false,
        reconnect: false,
      });
      expect(client['config'].baseUrl).toBe('http://localhost:8080');
      expect(client['config'].autoConnect).toBe(false);
      expect(client['config'].reconnect).toBe(false);
    });

    it('should strip trailing slash from baseUrl', () => {
      const client = new GoFlowClient('http://localhost:8080/');
      expect(client['config'].baseUrl).toBe('http://localhost:8080');
    });

    it('should generate wsUrl from baseUrl', () => {
      const client = new GoFlowClient({
        baseUrl: 'http://localhost:8080',
        autoConnect: false,
      });
      expect(client['config'].wsUrl).toBe('ws://localhost:8080/ws');
    });
  });

  describe('Event Handling', () => {
    it('should register and call event handlers', () => {
      const client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
      const handler = vi.fn();
      
      client.on('test', handler);
      client['emit']('test', { data: 'value' });
      
      expect(handler).toHaveBeenCalledWith({ data: 'value' });
    });

    it('should unsubscribe from events', () => {
      const client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
      const handler = vi.fn();
      
      const unsubscribe = client.on('test', handler);
      unsubscribe();
      client['emit']('test', { data: 'value' });
      
      expect(handler).not.toHaveBeenCalled();
    });

    it('should handle once() for one-time events', () => {
      const client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
      const handler = vi.fn();
      
      client.once('test', handler);
      client['emit']('test', { data: 'first' });
      client['emit']('test', { data: 'second' });
      
      expect(handler).toHaveBeenCalledTimes(1);
      expect(handler).toHaveBeenCalledWith({ data: 'first' });
    });
  });

  describe('Controllers', () => {
    it('should return AgentController', () => {
      const client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });

      expect(client.ai).toBeInstanceOf(AIController);
      expect(client.gateway).toBeInstanceOf(GatewayController);
      expect(client.connectors).toBeInstanceOf(ConnectController);
      expect(client.workspace).toBeInstanceOf(WorkspaceController);
      expect(client.dlq).toBeInstanceOf(DLQController);
      expect(client.events).toBeInstanceOf(EventsController);

      const agent = client.agent('test-agent');
      expect(agent).toBeInstanceOf(AgentController);
      expect(agent.id).toBe('test-agent');
    });

    it('should return WorkflowController', () => {
      const client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
      const workflow = client.workflow('test-workflow');
      expect(workflow).toBeInstanceOf(WorkflowController);
      expect(workflow.id).toBe('test-workflow');
    });

    it('should return QueueController', () => {
      const client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
      const queue = client.queue;
      expect(queue).toBeInstanceOf(QueueController);
    });

    it('should return SettingsController', () => {
      const client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
      const settings = client.settings;
      expect(settings).toBeInstanceOf(SettingsController);
    });

    it('should return ChannelController', () => {
      const client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
      const channel = client.channel('test-channel');
      expect(channel).toBeInstanceOf(ChannelController);
      expect(channel.name).toBe('test-channel');
    });
  });
});

describe('AgentController', () => {
  let client: GoFlowClient;

  beforeEach(() => {
    vi.clearAllMocks();
    client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
  });

  it('should run a task', async () => {
    const mockResponse = { output: 'Hello!', iterations: 2, success: true };
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve(mockResponse),
    });

    const agent = client.agent('agent-1');
    const result = await agent.run('Say hello');

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/agents/agent-1/run',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ task: 'Say hello', timeout: undefined }),
      })
    );
    expect(result).toEqual(mockResponse);
  });

  it('should get agent status', async () => {
    const mockStatus = { id: 'agent-1', status: 'idle', created_at: '2024-01-01' };
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve(mockStatus),
    });

    const agent = client.agent('agent-1');
    const status = await agent.status();

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/agents/agent-1',
      expect.any(Object)
    );
    expect(status).toEqual(mockStatus);
  });

  it('should stop agent', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({}),
    });

    const agent = client.agent('agent-1');
    await agent.stop();

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/agents/agent-1/stop',
      expect.objectContaining({ method: 'POST' })
    );
  });

  it('should reset agent', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({}),
    });

    const agent = client.agent('agent-1');
    await agent.reset();

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/agents/agent-1/reset',
      expect.objectContaining({ method: 'POST' })
    );
  });

  it('should delete agent', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({}),
    });

    const agent = client.agent('agent-1');
    await agent.delete();

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/agents/agent-1',
      expect.objectContaining({ method: 'DELETE' })
    );
  });

  it('should stream agent output via SSE', async () => {
    const encoder = new TextEncoder();
    const stream = new ReadableStream({
      start(controller) {
        controller.enqueue(encoder.encode('data: {"type":"chunk","content":"Hello "}\n\n'));
        controller.enqueue(encoder.encode('data: {"type":"chunk","content":"world"}\n\n'));
        controller.enqueue(encoder.encode('data: {"type":"done","output":"Hello world"}\n\n'));
        controller.close();
      },
    });

    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      body: stream,
    });

    const agent = client.agent('agent-1');
    const chunks: string[] = [];
    for await (const chunk of agent.runStream('Say hello')) {
      chunks.push(chunk);
    }

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/agents/agent-1/stream',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ task: 'Say hello' }),
      })
    );
    expect(chunks).toEqual(['Hello ', 'world']);
  });
});

describe('WorkflowController', () => {
  let client: GoFlowClient;

  beforeEach(() => {
    vi.clearAllMocks();
    client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
  });

  it('should start a workflow', async () => {
    const mockResponse = { id: 'wf-1', status: 'running' };
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve(mockResponse),
    });

    const workflow = client.workflow('order-processing');
    const result = await workflow.start({ orderId: '123' });

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/workflows/order-processing/start',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ input: { orderId: '123' } }),
      })
    );
    expect(result).toEqual(mockResponse);
  });

  it('should pause a workflow', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({}),
    });

    const workflow = client.workflow('wf-1');
    await workflow.pause();

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/workflows/wf-1/pause',
      expect.objectContaining({ method: 'POST' })
    );
  });

  it('should resume a workflow', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({}),
    });

    const workflow = client.workflow('wf-1');
    await workflow.resume();

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/workflows/wf-1/resume',
      expect.objectContaining({ method: 'POST' })
    );
  });

  it('should send a signal to workflow', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({}),
    });

    const workflow = client.workflow('wf-1');
    await workflow.signal('payment_received', { amount: 100 });

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/workflows/wf-1/signal',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ signal: 'payment_received', data: { amount: 100 } }),
      })
    );
  });
});

describe('QueueController', () => {
  let client: GoFlowClient;

  beforeEach(() => {
    vi.clearAllMocks();
    client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
  });

  it('should enqueue a job', async () => {
    const mockJob = { id: 'job-1', status: 'pending' };
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve(mockJob),
    });

    const job = await client.queue.enqueue('email', { to: 'user@example.com' });

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/queue/enqueue',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ name: 'email', data: { to: 'user@example.com' } }),
      })
    );
    expect(job).toEqual(mockJob);
  });

  it('should get a job', async () => {
    const mockJob = { id: 'job-1', status: 'completed', result: { sent: true } };
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve(mockJob),
    });

    const job = await client.queue.get('job-1');

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/queue/jobs/job-1',
      expect.any(Object)
    );
    expect(job).toEqual(mockJob);
  });

  it('should list jobs', async () => {
    const mockJobs = [
      { id: 'job-1', status: 'completed' },
      { id: 'job-2', status: 'pending' },
    ];
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve(mockJobs),
    });

    const jobs = await client.queue.list();

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/queue/jobs',
      expect.any(Object)
    );
    expect(jobs).toEqual(mockJobs);
  });

  it('should retry a job', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({}),
    });

    await client.queue.retry('job-1');

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/queue/jobs/job-1/retry',
      expect.objectContaining({ method: 'POST' })
    );
  });
});

describe('SettingsController', () => {
  let client: GoFlowClient;

  beforeEach(() => {
    vi.clearAllMocks();
    client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
  });

  it('should get settings', async () => {
    const mockSettings = {
      max_iterations: 10,
      default_timeout: 300,
      verbose_logging: false,
      allowed_origins: ['*'],
    };
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve(mockSettings),
    });

    const settings = await client.settings.get();

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/settings',
      expect.any(Object)
    );
    expect(settings).toEqual(mockSettings);
  });

  it('should update settings', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({}),
    });

    await client.settings.update({ max_iterations: 20 });

    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/settings',
      expect.objectContaining({
        method: 'PUT',
        body: JSON.stringify({ max_iterations: 20 }),
      })
    );
  });
});

describe('Error Handling', () => {
  let client: GoFlowClient;

  beforeEach(() => {
    vi.clearAllMocks();
    client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
  });

  it('should throw error on failed request', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: false,
      status: 404,
      json: () => Promise.resolve({ error: 'Agent not found' }),
    });

    const agent = client.agent('nonexistent');
    
    await expect(agent.status()).rejects.toThrow('Agent not found');
  });

  it('should handle network errors', async () => {
    (global.fetch as any).mockRejectedValueOnce(new Error('Network error'));

    const agent = client.agent('agent-1');
    
    await expect(agent.status()).rejects.toThrow('Network error');
  });
});

describe('AIController & GatewayController', () => {
  let client: GoFlowClient;

  beforeEach(() => {
    vi.clearAllMocks();
    client = new GoFlowClient({
      baseUrl: 'http://localhost:8080',
      apiKey: 'secret-token',
      autoConnect: false,
    });
  });

  it('should generate text and structured objects with Bearer auth', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({ text: '{"score":9}', output: { score: 9 }, usage: { input_tokens: 1, output_tokens: 2, total_tokens: 3 } }),
    });

    const res = await client.ai.generateObject<{ score: number }>({
      model: 'openai/gpt-4o',
      prompt: 'Rate this',
      schema: { type: 'object', properties: { score: { type: 'number' } } },
    });

    expect(res.object).toEqual({ score: 9 });
    expect(global.fetch).toHaveBeenCalledWith(
      'http://localhost:8080/api/ai/generate',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({
          Authorization: 'Bearer secret-token',
        }),
      })
    );
  });

  it('should stream AI parts via SSE', async () => {
    const encoder = new TextEncoder();
    const stream = new ReadableStream({
      start(controller) {
        controller.enqueue(encoder.encode('data: {"type":"text-delta","text":"Hi "}\n\n'));
        controller.enqueue(encoder.encode('data: {"type":"result","text":"Hi there"}\n\n'));
        controller.close();
      },
    });
    (global.fetch as any).mockResolvedValueOnce({ ok: true, body: stream });

    const parts: any[] = [];
    for await (const part of client.ai.streamText({ prompt: 'Hello' })) {
      parts.push(part);
    }
    expect(parts).toHaveLength(2);
    expect(parts[0].text).toBe('Hi ');
    expect(parts[1].type).toBe('result');
  });

  it('should call embed, embedMany, and compute cosineSimilarity', async () => {
    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({ value: 'hello', embedding: [1, 0] }),
    });
    const single = await client.ai.embed('hello');
    expect(single.embedding).toEqual([1, 0]);

    (global.fetch as any).mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({ values: ['a', 'b'], embeddings: [[1, 0], [0, 1]] }),
    });
    const batch = await client.ai.embedMany(['a', 'b']);
    expect(batch.embeddings).toHaveLength(2);
    expect(cosineSimilarity([1, 0], [1, 0])).toBeCloseTo(1);
    expect(cosineSimilarity([1, 0], [0, 1])).toBeCloseTo(0);
  });

  it('should query gateway stats, providers, and generate', async () => {
    (global.fetch as any)
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ openai: { requests: 4, total_tokens: 100 } }) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve([{ name: 'openai', cost_per_1k: 0.005 }]) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ text: 'routed' }) });

    const stats = await client.gateway.stats();
    expect(stats.openai.requests).toBe(4);
    const providers = await client.gateway.providers();
    expect(providers[0].name).toBe('openai');
    const gen = await client.gateway.generate({
      model: 'openai/gpt-4o',
      prompt: 'hi',
      routing: { sort: 'cost', fallbacks: ['anthropic/claude-3-7-sonnet'] },
    });
    expect(gen.text).toBe('routed');
  });
});

describe('ConnectController, WorkspaceController, Workflows, DLQ & Events', () => {
  let client: GoFlowClient;

  beforeEach(() => {
    vi.clearAllMocks();
    client = new GoFlowClient({ baseUrl: 'http://localhost:8080', autoConnect: false });
  });

  it('should manage connectors, installations, links, tokens, and triggers', async () => {
    (global.fetch as any)
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve([{ provider: 'github' }]) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ id: 'c1', provider: 'github', name: 'gh' }) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ status: 'attached' }) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ token: 'tok-123', token_type: 'Bearer' }) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ id: 'trig-1', event: 'push' }) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ dispatched: 1 }) });

    const catalog = await client.connectors.discover('github');
    expect(catalog[0].provider).toBe('github');

    const conn = await client.connectors.create({ provider: 'github', name: 'gh', auth_type: 'oauth2' });
    expect(conn.name).toBe('gh');

    await client.connectors.attach('github/gh', 'proj-1', 'production');
    const tok = await client.connectors.getToken({
      connector: 'github/gh',
      subject: { type: 'user', id: 'u1' },
      project_id: 'proj-1',
    });
    expect(tok.token).toBe('tok-123');

    const trig = await client.connectors.registerTrigger({ connector: 'github/gh', event: 'push' });
    expect(trig.id).toBe('trig-1');

    const disp = await client.connectors.dispatchTrigger('github/gh', 'push', { ref: 'main' }, 'sha256=abc');
    expect(disp.dispatched).toBe(1);
  });

  it('should run durable workspace turns, list sessions/skills, and manage memory', async () => {
    (global.fetch as any)
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ session_id: 's1', turn: { assistant: 'Done' } }) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ sessions: ['s1'] }) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ deploy: '# Deploy Skill' }) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ status: 'saved', key: 'pref' }) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve([{ key: 'pref', value: 'dark' }]) });

    const run = await client.workspace.run({ session_id: 's1', principal: 'alice', message: 'hello' });
    expect(run.turn.assistant).toBe('Done');
    expect(await client.workspace.listSessions()).toEqual(['s1']);
    expect(await client.workspace.listSkills()).toHaveProperty('deploy');
    await client.workspace.saveMemory({ slot: 'default', principal: 'alice', key: 'pref', value: 'dark' });
    const mem = await client.workspace.recallMemory('default', 'alice');
    expect(mem[0].value).toBe('dark');
  });

  it('should resume durable hooks, trigger webhooks, stream workflow steps, and query DLQ/events', async () => {
    const encoder = new TextEncoder();
    const wfStream = new ReadableStream({
      start(controller) {
        controller.enqueue(encoder.encode('data: {"run_id":"wf-1","step_name":"step1","data":{"ok":true}}\n\n'));
        controller.enqueue(encoder.encode('data: [DONE]\n\n'));
        controller.close();
      },
    });

    (global.fetch as any)
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ status: 'resumed' }) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve({ ok: true }) })
      .mockResolvedValueOnce({ ok: true, body: wfStream })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve([{ id: 'dlq-1' }]) })
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve([{ id: 'ev-1', type: 'job.queued' }]) });

    await client.resumeWorkflowHook('hook-tok', { approved: true });
    expect(await client.triggerWorkflowWebhook('wh-tok', { event: 'paid' })).toEqual({ ok: true });

    const chunks: any[] = [];
    for await (const chunk of client.workflow('wf-1').stream()) {
      chunks.push(chunk);
    }
    expect(chunks[0].step_name).toBe('step1');

    const dlq = await client.dlq.list();
    expect(dlq[0].id).toBe('dlq-1');
    const evs = await client.events.list({ limit: 10 });
    expect(evs[0].type).toBe('job.queued');
  });
});

describe('Framework-Agnostic UI & SSR Compatibility', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('should support SSR without global WebSocket, same-origin baseUrl, and custom fetch', async () => {
    const prevWS = (global as any).WebSocket;
    (global as any).WebSocket = undefined;
    const customFetch = vi.fn().mockResolvedValueOnce({
      ok: true,
      json: () => Promise.resolve({ pending: 2, running: 1 }),
    });

    const client = new GoFlowClient({
      baseUrl: '',
      fetch: customFetch as any,
      autoConnect: true,
    });

    const stats = await client.queue.stats();
    expect(stats.pending).toBe(2);
    expect(customFetch).toHaveBeenCalledWith('/api/queue/stats', expect.any(Object));

    (global as any).WebSocket = prevWS;
  });

  it('should provide ChatSession with reactive subscribe/getSnapshot/watch/asSvelteStore', async () => {
    const encoder = new TextEncoder();
    const stream = new ReadableStream({
      start(controller) {
        controller.enqueue(encoder.encode('data: {"type":"text-delta","text":"Hello "}\n\n'));
        controller.enqueue(encoder.encode('data: {"type":"text-delta","text":"framework!"}\n\n'));
        controller.enqueue(encoder.encode('data: {"type":"result","text":"Hello framework!","usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}\n\n'));
        controller.close();
      },
    });
    const customFetch = vi.fn().mockResolvedValueOnce({ ok: true, body: stream });

    const client = new GoFlowClient({
      baseUrl: 'http://localhost:8080',
      fetch: customFetch as any,
      autoConnect: false,
    });

    const chat = client.createChat({ model: 'openai/gpt-4o', instructions: 'Be helpful.' });
    const reactChanges = vi.fn();
    const svelteSnapshots: any[] = [];

    const unsubReact = chat.subscribe(reactChanges);
    const unsubSvelte = chat.asSvelteStore().subscribe((val) => svelteSnapshots.push(val));

    // Svelte contract emits initial state synchronously; React subscribe does not
    expect(reactChanges).toHaveBeenCalledTimes(0);
    expect(svelteSnapshots).toHaveLength(1);
    expect(svelteSnapshots[0].status).toBe('idle');

    const reply = await chat.send('Say hi');
    expect(reply?.content).toBe('Hello framework!');
    expect(chat.getSnapshot().status).toBe('idle');
    expect(chat.getSnapshot().messages).toHaveLength(2);
    expect(chat.getSnapshot().usage?.total_tokens).toBe(5);
    expect(reactChanges).toHaveBeenCalled();

    unsubReact();
    unsubSvelte();
  });

  it('should provide PlatformMonitor refresh for custom dashboards', async () => {
    const customFetch = vi.fn().mockImplementation((url: string) => {
      if (url.endsWith('/api/queue/stats')) return Promise.resolve({ ok: true, json: () => Promise.resolve({ pending: 5 }) });
      if (url.endsWith('/api/gateway/providers')) return Promise.resolve({ ok: true, json: () => Promise.resolve([{ name: 'openai' }]) });
      return Promise.resolve({ ok: true, json: () => Promise.resolve([]) });
    });

    const client = new GoFlowClient({ baseUrl: '', fetch: customFetch as any, autoConnect: false });
    const monitor = client.createMonitor();
    await monitor.refresh();

    const snap = monitor.getSnapshot();
    expect(snap.stats?.pending).toBe(5);
    expect(snap.gatewayProviders[0].name).toBe('openai');
    expect(snap.loading).toBe(false);
    monitor.destroy();
  });
});
