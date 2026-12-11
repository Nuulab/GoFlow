import { highlight } from 'fumadocs-core/highlight';
import { CodeBlock, Pre } from 'fumadocs-ui/components/codeblock';
import { ShowcaseTabs } from './showcase-tabs';

const SAMPLES = [
  {
    label: 'Agent',
    file: 'agent.go',
    lang: 'go',
    code: `llm := openai.New(os.Getenv("OPENAI_API_KEY"), openai.WithModel("gpt-4o"))

registry := tools.BuiltinTools()
must(tools.WebToolkit().RegisterTo(registry))
must(tools.FileToolkit("./reports").RegisterTo(registry))

a := agent.New(llm, registry,
	agent.WithMaxIterations(8),
	agent.WithHooks(agent.LoggingHooks(log.Printf)),
)

res, err := a.Run(ctx, "Summarize this week's incident reports")
fmt.Println(res.Output, res.Iterations)`,
  },
  {
    label: 'Harness',
    file: 'harness.go',
    lang: 'go',
    code: `sess, err := harness.NewSession(harness.SessionConfig{
	WorkDir:     ".",
	SessionPath: ".goflow/sessions/feature.jsonl",
	Model:       "anthropic/claude-opus-5-5",
	Profile:     harness.ProfileSafe, // 4 core tools: read, write, edit, bash
})
must(err)

sess.Subscribe(func(ev harness.Event) {
	if ev.Kind == harness.EventTextDelta { fmt.Print(ev.Text) }
})

res, err := sess.Prompt(ctx, "Fix the flaky auth retry test and run go test -race")
must(sess.SetModel("openai/gpt-6.2-sol")) // hot-swap mid-session without losing tree history`,
  },
  {
    label: 'Gateway',
    file: 'gateway.go',
    lang: 'go',
    code: `gw := gateway.NewFromEnv() // OPENAI_, ANTHROPIC_, GEMINI_, AI_GATEWAY_API_KEY

model := gw.Model("anthropic/claude-sonnet-4-5", gateway.RoutingOptions{
	Fallbacks: []string{"openai/gpt-4o", "google/gemini-2.5-flash"},
	Sort:      gateway.SortLatency,
})

res, err := ai.GenerateText(ctx, ai.GenerateTextRequest{
	Model:  model, // any core.LLM: failover is transparent
	Prompt: "Classify this ticket: " + ticket,
})`,
  },
  {
    label: 'Workflow',
    file: 'refund.go',
    lang: 'go',
    code: `refund := workflow.New("refund").
	Step("charge-lookup", lookupCharge).
		Retry(workflow.NewRetryPolicy().Attempts(5).Exponential(time.Second, time.Minute)).
		Then().
	AwaitApproval("manager", []string{"ops@acme.dev"}).
		Timeout(48 * time.Hour).
		Then().
	Step("issue-refund", issueRefund).
		Compensate(reverseRefund).
		Then().
	Build()

engine.Register(refund)
runID, err := engine.Start(ctx, "refund", map[string]any{"charge": "ch_3Q"})`,
  },
  {
    label: 'TypeScript',
    file: 'chat.tsx',
    lang: 'tsx',
    code: `import { GoFlowClient } from '@nuulab/goflow';
import { useSyncExternalStore } from 'react';

const chat = new GoFlowClient({ baseUrl: '' }).createChat({ model: 'openai/gpt-4o-mini' });

export function Chat() {
  const { messages, status } = useSyncExternalStore(
    chat.subscribe, () => chat.getSnapshot(), () => chat.getSnapshot(),
  );
  return <Thread messages={messages} streaming={status === 'streaming'} onSend={(t) => chat.send(t)} />;
}`,
  },
];

export async function CodeShowcase() {
  const rendered = await Promise.all(
    SAMPLES.map((s) =>
      highlight(s.code, {
        lang: s.lang,
        themes: { light: 'github-light', dark: 'github-dark' },
        defaultColor: false,
        components: {
          pre: (props) => (
            <CodeBlock className="my-0 rounded-none border-0 bg-transparent shadow-none">
              <Pre {...props} />
            </CodeBlock>
          ),
        },
      }),
    ),
  );

  return <ShowcaseTabs tabs={SAMPLES.map((s, i) => ({ label: s.label, file: s.file, content: rendered[i] }))} />;
}
