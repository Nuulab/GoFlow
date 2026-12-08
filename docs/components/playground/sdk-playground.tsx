'use client';

import { useMemo, useState } from 'react';
import { cn } from '@/lib/cn';
import {
  features,
  frameworks,
  generateSnippet,
  installCommand,
  type FeatureId,
  type FrameworkId,
} from '@/lib/playground/sdk-snippets';
import { CodePanel, CopyButton, Field, PlaygroundFrame, TextInput } from './primitives';

export function SdkPlayground({
  framework: initialFramework = 'react',
  feature: initialFeature = 'chat',
}: {
  framework?: FrameworkId;
  feature?: FeatureId;
}) {
  const [framework, setFramework] = useState<FrameworkId>(initialFramework);
  const [feature, setFeature] = useState<FeatureId>(initialFeature);
  const [model, setModel] = useState('openai/gpt-4o-mini');
  const [baseUrl, setBaseUrl] = useState('http://localhost:8080');

  const files = useMemo(
    () => generateSnippet(framework, feature, { model, baseUrl }),
    [framework, feature, model, baseUrl],
  );
  const install = installCommand(framework);
  const fw = frameworks.find((f) => f.id === framework)!;

  return (
    <PlaygroundFrame
      title="SDK Code Generator"
      description="Pick a framework and a capability. Snippets use only the public @nuulab/goflow API."
    >
      <div className="grid @4xl:grid-cols-[minmax(0,17rem)_minmax(0,1fr)]">
        <div className="flex min-w-0 flex-col gap-4 border-b p-4 @4xl:border-r @4xl:border-b-0">
          <fieldset>
            <legend className="mb-2 text-xs font-medium text-fd-muted-foreground">Framework</legend>
            <div className="flex flex-wrap gap-1.5">
              {frameworks.map((f) => (
                <button
                  key={f.id}
                  type="button"
                  aria-pressed={f.id === framework}
                  onClick={() => setFramework(f.id)}
                  className={cn(
                    'rounded-full border px-2.5 py-1 text-xs font-medium transition',
                    f.id === framework
                      ? 'border-transparent bg-fd-primary text-fd-primary-foreground'
                      : 'text-fd-muted-foreground hover:bg-fd-accent hover:text-fd-foreground',
                  )}
                >
                  {f.label}
                </button>
              ))}
            </div>
          </fieldset>

          <fieldset>
            <legend className="mb-2 text-xs font-medium text-fd-muted-foreground">Capability</legend>
            <div className="flex flex-col gap-1">
              {features.map((f) => (
                <button
                  key={f.id}
                  type="button"
                  aria-pressed={f.id === feature}
                  onClick={() => setFeature(f.id)}
                  className={cn(
                    'rounded-lg border px-3 py-2 text-left transition',
                    f.id === feature ? 'border-fd-primary/50 bg-fd-primary/5' : 'border-transparent hover:bg-fd-accent/60',
                  )}
                >
                  <span className="block text-sm font-medium">{f.label}</span>
                  <span className="block font-mono text-[11px] text-fd-muted-foreground">{f.description}</span>
                </button>
              ))}
            </div>
          </fieldset>

          <Field label="Model">
            <TextInput value={model} onChange={(e) => setModel(e.target.value)} spellCheck={false} />
          </Field>
          <Field label="GoFlow server URL">
            <TextInput value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} spellCheck={false} />
          </Field>
        </div>

        <div className="flex min-w-0 flex-col">
          <div className="flex items-start gap-2 border-b bg-fd-background/40 px-4 py-2.5">
            <pre className="min-w-0 flex-1 overflow-x-auto font-mono text-xs leading-relaxed text-fd-muted-foreground">
              {install}
            </pre>
            <CopyButton text={install} />
          </div>
          <CodePanel
            key={`${framework}-${feature}`}
            tabs={files.map((f) => ({ label: f.name, lang: f.lang, code: f.code }))}
            className="flex-1"
          />
          <p className="border-t px-4 py-2.5 text-[11px] text-fd-muted-foreground">
            {fw.server
              ? 'Server-capable framework: keep GOFLOW_API_KEY on the server and proxy browser calls through /api.'
              : "Browser framework: baseUrl '' calls /api on the same origin. Proxy it to GoFlow in your dev server or edge."}
          </p>
        </div>
      </div>
    </PlaygroundFrame>
  );
}
