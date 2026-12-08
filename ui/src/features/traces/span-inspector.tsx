// The span inspector: the panel beside the waterfall (panel
// form). Properties, the error, the record chain (job → workflow → agent →
// tool → llm), attributes, events, and input/output previews.
import { ArrowLeft, ArrowRight, ChevronUp, Link2, Search, X } from 'lucide-react';
import * as React from 'react';
import { Link } from 'react-router';
import { KindIcon, kindLabel } from '@/components/console/kinds';
import { CopyButton, MonoBlock, Property, PropertyList, TextLink } from '@/components/console/primitives';
import { StatusPill } from '@/components/console/status';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Tooltip } from '@/components/ui/tooltip';
import { cn } from '@/lib/cn';
import { clockTime, duration, isoTime, prettyJson } from '@/lib/format';
import { linksForSpan, type RecordLink } from '@/lib/links';
import { maskSecrets, maskSecretsInText, traceparent } from '@/lib/trace-analysis';
import { spanEndMs, spanStartMs } from '@/lib/trace-tree';
import type { SpanData } from '@/types/api';
import { LlmCallDetails, Prompt, Response } from './llm-call';

function InspectorSection({ title, children, count }: { title: string; children: React.ReactNode; count?: number }) {
  return (
    <section className="flex flex-col gap-2 border-b border-border px-panel py-3 last:border-b-0">
      <h3 className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
        {title}
        {count !== undefined ? <span className="tabular-nums">{count}</span> : null}
      </h3>
      {children}
    </section>
  );
}

function valueText(v: unknown): string {
  if (v === null) return 'null';
  if (typeof v === 'object') return prettyJson(v);
  return String(v);
}

function Attributes({ attrs }: { attrs: Record<string, unknown> }) {
  const [filter, setFilter] = React.useState('');
  const entries = Object.entries(attrs).sort(([a], [b]) => a.localeCompare(b));
  const shown = filter ? entries.filter(([k, v]) => `${k} ${valueText(v)}`.toLowerCase().includes(filter.toLowerCase())) : entries;
  return (
    <div className="flex flex-col gap-2">
      {entries.length > 8 ? (
        <div className="relative">
          <Search className="pointer-events-none absolute top-1/2 left-2 size-3.5 -translate-y-1/2 text-muted-foreground" aria-hidden />
          <Input aria-label="Filter attributes" placeholder="Filter attributes" value={filter} onChange={(e) => setFilter(e.target.value)} className="h-7 pl-7" />
        </div>
      ) : null}
      <table className="w-full text-xs">
        <tbody>
          {shown.map(([k, v]) => {
            const text = valueText(v);
            return (
              <tr key={k} className="group/attr border-b border-border last:border-b-0">
                <th scope="row" className="w-[40%] max-w-0 py-1.5 pr-2 text-left align-top font-mono font-normal break-all text-muted-foreground">
                  {k}
                </th>
                <td className="py-1.5 align-top font-mono break-all whitespace-pre-wrap">
                  <span className="flex items-start gap-1">
                    <span className="min-w-0 flex-1">{text}</span>
                    <span className="flex shrink-0 opacity-0 group-hover/attr:opacity-100 focus-within:opacity-100 [@media(hover:none)]:opacity-100">
                      <Tooltip content={`Find traces with ${k}=${text.slice(0, 40)}`}>
                        <Link
                          to={`/traces?attr=${encodeURIComponent(`${k}:${text}`)}&window=all`}
                          aria-label={`Find traces where ${k} is ${text}`}
                          className="inline-flex size-6 items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
                        >
                          <Search className="size-3.5" strokeWidth={1.5} />
                        </Link>
                      </Tooltip>
                      <CopyButton value={text} label={`Copy ${k}`} />
                    </span>
                  </span>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {filter && !shown.length ? <p className="text-xs text-muted-foreground">No attributes match.</p> : null}
    </div>
  );
}

function Chain({ links }: { links: (RecordLink & { inherited: boolean })[] }) {
  if (!links.length) return <p className="text-sm text-muted-foreground">No job, workflow, agent, tool or model is recorded on this span or its parents.</p>;
  return (
    <ol className="flex flex-col">
      {links.map((l, i) => (
        <li key={`${l.kind}-${l.value}`} className="flex min-h-8 items-center gap-2 text-sm">
          <span className="flex w-5 shrink-0 justify-center text-subtle-foreground" aria-hidden>
            {i === 0 ? <Link2 className="size-3.5" strokeWidth={1.5} /> : '↳'}
          </span>
          <span className="w-24 shrink-0 text-xs text-muted-foreground">{l.label}</span>
          <TextLink to={l.to} className="min-w-0 truncate font-mono text-xs">
            {l.value}
          </TextLink>
          {l.inherited ? <span className="shrink-0 text-2xs text-subtle-foreground">from a parent</span> : null}
        </li>
      ))}
    </ol>
  );
}

const chainOrder: RecordLink['kind'][] = ['project', 'work_order', 'mission', 'stage', 'job', 'workflow', 'agent', 'tool', 'llm'];

export function SpanInspector({
  span,
  spans,
  traceStartMs,
  now,
  onClose,
  onSelect,
  onPrev,
  onNext,
}: {
  span: SpanData;
  spans: SpanData[];
  traceStartMs: number;
  now: number;
  onClose: () => void;
  onSelect: (id: string) => void;
  onPrev?: () => void;
  onNext?: () => void;
}) {
  const byId = React.useMemo(() => new Map(spans.map((s) => [s.span_id, s])), [spans]);
  const parent = span.parent_id ? byId.get(span.parent_id) : undefined;
  const children = spans.filter((s) => s.parent_id === span.span_id);

  // The record chain: links on this span first, then those its ancestors add.
  const chain = React.useMemo(() => {
    const seen = new Map<string, RecordLink & { inherited: boolean }>();
    let cur: SpanData | undefined = span;
    let depth = 0;
    const guard = new Set<string>();
    while (cur && !guard.has(cur.span_id) && depth < 64) {
      guard.add(cur.span_id);
      for (const l of linksForSpan(cur)) if (!seen.has(l.kind)) seen.set(l.kind, { ...l, inherited: depth > 0 });
      cur = cur.parent_id ? byId.get(cur.parent_id) : undefined;
      depth++;
    }
    return chainOrder.flatMap((k) => (seen.get(k) ? [seen.get(k)!] : []));
  }, [span, byId]);

  const start = spanStartMs(span);
  const end = spanEndMs(span, now);
  const running = span.status === 'running';
  const tp = traceparent(span.trace_id, span.span_id);
  const attrs = React.useMemo(() => maskSecrets(span.attrs ?? {}), [span.attrs]);
  const isLlm = span.kind === 'llm';

  return (
    <aside aria-label={`Span ${span.name}`} className="flex h-full min-h-0 flex-col bg-background" data-gf="span-inspector">
      <div className="flex shrink-0 flex-col gap-2 border-b border-border px-panel py-3">
        <div className="flex items-start gap-2">
          <KindIcon kind={span.kind} className="mt-1" />
          <h2 className="min-w-0 flex-1 text-md font-semibold break-words">{span.name}</h2>
          <div className="flex shrink-0 items-center">
            <Tooltip content="Previous span  [">
              <Button variant="ghost" size="icon-sm" aria-label="Previous span" disabled={!onPrev} onClick={onPrev}>
                <ArrowLeft />
              </Button>
            </Tooltip>
            <Tooltip content="Next span  ]">
              <Button variant="ghost" size="icon-sm" aria-label="Next span" disabled={!onNext} onClick={onNext}>
                <ArrowRight />
              </Button>
            </Tooltip>
            <Tooltip content="Close  Esc">
              <Button variant="ghost" size="icon-sm" aria-label="Close inspector" onClick={onClose}>
                <X />
              </Button>
            </Tooltip>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <StatusPill machine="span" value={span.status} variant="pill" />
          <span className="text-xs text-muted-foreground">{kindLabel(span.kind)}</span>
          <span className="text-xs text-muted-foreground tabular-nums">
            {duration(end - start) ?? 'Unknown'}
            {running ? ' so far' : ''}
          </span>
        </div>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {span.error ? (
          <div className="border-b border-border px-panel py-3">
            <Alert tone="danger" title="Error">
              <MonoBlock value={span.error} label="Error" wrap className="mt-1 bg-background" />
            </Alert>
          </div>
        ) : null}
        <InspectorSection title="Span">
          <PropertyList>
            <Property label="Span id">
              <span className="font-mono text-xs break-all">{span.span_id}</span>
              <CopyButton value={span.span_id} label="Copy span id" />
            </Property>
            <Property label="Trace id">
              <span className="flex min-w-0 flex-1 flex-nowrap items-center gap-1">
                <span className="min-w-0 truncate font-mono text-xs">{span.trace_id}</span>
                <CopyButton value={span.trace_id} label="Copy trace id" className="shrink-0" />
              </span>
            </Property>
            {tp ? (
              <Property label="traceparent">
                <span className="flex min-w-0 flex-1 flex-nowrap items-center gap-1">
                  <Tooltip content="W3C traceparent that continues this trace from this span. Send it as the traceparent header.">
                    <span className="min-w-0 truncate font-mono text-xs" tabIndex={0}>
                      {tp}
                    </span>
                  </Tooltip>
                  <CopyButton value={tp} label="Copy traceparent" className="shrink-0" />
                </span>
              </Property>
            ) : null}
            <Property label="Parent">
              {parent ? (
                <button type="button" onClick={() => onSelect(parent.span_id)} className="inline-flex min-w-0 items-center gap-1 text-primary-text outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">
                  <ChevronUp className="size-3.5 shrink-0" strokeWidth={1.5} aria-hidden />
                  <span className="truncate">{parent.name}</span>
                </button>
              ) : span.parent_id ? (
                <span className="inline-flex min-w-0 items-center gap-1">
                  <span className="truncate font-mono text-xs text-muted-foreground">{span.parent_id} (not in this trace)</span>
                  <CopyButton value={span.parent_id} label="Copy parent span id" />
                </span>
              ) : (
                <span className="text-muted-foreground">Root span</span>
              )}
            </Property>
            <Property label="Started">
              <Tooltip content={isoTime(span.start)}>
                <span className="font-mono text-xs tabular-nums">{clockTime(span.start, true) ?? 'Unknown'}</span>
              </Tooltip>
              <span className="text-xs text-muted-foreground tabular-nums">+{duration(start - traceStartMs) ?? '0 ms'}</span>
            </Property>
            <Property label="Ended">
              {running ? (
                <span className="text-info-text">Still running</span>
              ) : (
                <Tooltip content={isoTime(span.end)}>
                  <span className="font-mono text-xs tabular-nums">{clockTime(span.end, true) ?? 'Not recorded'}</span>
                </Tooltip>
              )}
            </Property>
            <Property label="Children">
              <span className="tabular-nums">{children.length}</span>
            </Property>
          </PropertyList>
        </InspectorSection>
        {isLlm ? (
          <InspectorSection title="Model call">
            <LlmCallDetails span={span} spans={spans} onSelect={onSelect} />
          </InspectorSection>
        ) : null}
        <InspectorSection title="Links">
          <Chain links={chain} />
        </InspectorSection>
        <InspectorSection title="Attributes" count={Object.keys(attrs).length}>
          {Object.keys(attrs).length ? <Attributes attrs={attrs} /> : <p className="text-sm text-muted-foreground">No attributes recorded.</p>}
        </InspectorSection>
        <InspectorSection title="Events" count={span.events?.length ?? 0}>
          {span.events?.length ? (
            <ol className="flex flex-col gap-2">
              {span.events.map((ev, i) => (
                <li key={i} className="flex flex-col gap-1">
                  <div className="flex items-baseline gap-2 text-sm">
                    <Tooltip content={isoTime(ev.time)}>
                      <span className="font-mono text-xs text-muted-foreground tabular-nums">+{duration(Date.parse(ev.time) - start) ?? '?'}</span>
                    </Tooltip>
                    <span className={cn('font-medium', /error|fail|retry/i.test(ev.name) && 'text-warn-text')}>{ev.name}</span>
                  </div>
                  {ev.attrs && Object.keys(ev.attrs).length ? <MonoBlock value={maskSecrets(ev.attrs)} json label={`${ev.name} attributes`} maxHeight="max-h-40" /> : null}
                </li>
              ))}
            </ol>
          ) : (
            <p className="text-sm text-muted-foreground">No events recorded.</p>
          )}
        </InspectorSection>
        {isLlm ? (
          <>
            <InspectorSection title="Prompt">
              <Prompt input={span.input} />
            </InspectorSection>
            <InspectorSection title="Response">
              <Response span={span} />
            </InspectorSection>
          </>
        ) : (
          <>
            <InspectorSection title="Input">
              <MonoBlock value={maskSecretsInText(span.input)} json label="Input" emptyText="Not recorded" />
            </InspectorSection>
            <InspectorSection title="Output">
              <MonoBlock value={maskSecretsInText(span.output)} json label="Output" emptyText={running ? 'Not recorded yet: the span is still running' : 'Not recorded'} />
            </InspectorSection>
          </>
        )}
      </div>
    </aside>
  );
}

export function SpanInspectorEmpty() {
  return (
    <div className="flex h-full flex-col items-center gap-2 px-6 pt-24 text-center">
      <p className="text-sm text-muted-foreground">Select a span to see its attributes, events, input and output.</p>
      <p className="text-xs text-muted-foreground">
        Use <kbd className="font-mono">↑</kbd> <kbd className="font-mono">↓</kbd> and <kbd className="font-mono">Enter</kbd>, or click a row.
      </p>
    </div>
  );
}
