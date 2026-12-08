// A model call in the span inspector: provider and model, usage and cost,
// latency, the gateway's failover chain, the prompt as chat turns and the
// response with its tool calls. Previews are what pkg/trace recorded: secret
// keys are redacted at record time (and masked again here) and text is
// truncated at 4 KB.
import { ArrowRight } from 'lucide-react';
import { MonoBlock, Property, PropertyList } from '@/components/console/primitives';
import { StatusPill } from '@/components/console/status';
import { Tooltip } from '@/components/ui/tooltip';
import { cn } from '@/lib/cn';
import { count, duration, isoTime, tokens, usd } from '@/lib/format';
import { failoverChain, llmCall, maskSecretsInText, parseMessages, parseResponseToolCalls, type ChatTurn } from '@/lib/trace-analysis';
import type { SpanData } from '@/types/api';

const truncatedRe = /…\[(\d+) more bytes\]$/;

function TruncatedNote({ text }: { text?: string }) {
  const m = text ? truncatedRe.exec(text) : null;
  if (!m) return null;
  return <p className="text-xs text-muted-foreground">Preview only: {count(Number(m[1]))} more bytes were not recorded.</p>;
}

function Turn({ t }: { t: ChatTurn }) {
  return (
    <li className="flex flex-col gap-1 rounded-md border border-border bg-background p-2">
      <span className={cn('text-2xs font-medium tracking-wide uppercase', t.role === 'system' ? 'text-warn-text' : t.role === 'assistant' ? 'text-info-text' : 'text-muted-foreground')}>
        {t.role}
        {t.toolName ? <span className="ml-1 font-mono normal-case">{t.toolName}</span> : null}
      </span>
      {t.content ? <p className="max-h-60 overflow-y-auto font-mono text-xs leading-[18px] break-words whitespace-pre-wrap">{t.content}</p> : null}
      {t.toolCalls?.map((c, i) => (
        <div key={i} className="flex flex-col gap-0.5">
          <span className="font-mono text-xs text-muted-foreground">→ {c.name}</span>
          {c.args ? <MonoBlock value={c.args} json label={`${c.name} arguments`} maxHeight="max-h-32" /> : null}
        </div>
      ))}
    </li>
  );
}

export function Prompt({ input }: { input?: string }) {
  const text = maskSecretsInText(input);
  const turns = parseMessages(text);
  if (!text) return <p className="text-sm text-muted-foreground">Not recorded</p>;
  return (
    <div className="flex flex-col gap-2">
      {turns ? (
        <ol className="flex flex-col gap-1.5" aria-label="Prompt messages">
          {turns.map((t, i) => (
            <Turn key={i} t={t} />
          ))}
        </ol>
      ) : (
        <MonoBlock value={text} json wrap label="Prompt" />
      )}
      <TruncatedNote text={text} />
    </div>
  );
}

export function Response({ span }: { span: SpanData }) {
  const text = maskSecretsInText(span.output);
  const c = llmCall(span);
  const calls = parseResponseToolCalls(text);
  const names = calls.length ? calls.map((x) => x.name) : c.toolCalls;
  return (
    <div className="flex flex-col gap-2">
      {calls.length ? (
        <ul className="flex flex-col gap-1.5" aria-label="Tool calls in the response">
          {calls.map((t, i) => (
            <li key={i} className="flex flex-col gap-0.5">
              <span className="font-mono text-xs">→ {t.name}</span>
              {t.args ? <MonoBlock value={t.args} json label={`${t.name} arguments`} maxHeight="max-h-32" /> : null}
            </li>
          ))}
        </ul>
      ) : (
        <MonoBlock value={text} json wrap label="Response" emptyText={span.status === 'running' ? 'Not recorded yet: the call is still running' : 'Not recorded'} />
      )}
      {!calls.length && names.length ? (
        <p className="text-xs text-muted-foreground">
          Tool calls: <span className="font-mono text-foreground">{names.join(', ')}</span>
        </p>
      ) : null}
      <TruncatedNote text={text} />
    </div>
  );
}

function Chain({ span, spans, onSelect }: { span: SpanData; spans: SpanData[]; onSelect: (id: string) => void }) {
  const chain = failoverChain(span, spans);
  if (chain.length < 2) return null;
  return (
    <div className="flex flex-col gap-1.5">
      <h4 className="text-xs font-medium text-muted-foreground">Failover chain</h4>
      <ol className="flex flex-col gap-1" aria-label="Gateway attempts">
        {chain.map((s, i) => {
          const c = llmCall(s);
          const cur = s.span_id === span.span_id;
          return (
            <li key={s.span_id} className="flex items-start gap-1.5">
              <span className="w-4 pt-1 text-center text-subtle-foreground" aria-hidden>
                {i === 0 ? '' : <ArrowRight className="size-3" />}
              </span>
              <button
                type="button"
                onClick={() => onSelect(s.span_id)}
                aria-current={cur ? 'true' : undefined}
                className={cn('flex min-w-0 flex-1 flex-col gap-0.5 rounded-md border border-border px-2 py-1 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring', cur && 'border-ring bg-accent')}
              >
                <span className="flex min-w-0 items-center gap-2 text-xs">
                  <span className="text-muted-foreground tabular-nums">#{c.attempt ?? i + 1}</span>
                  <span className="truncate font-mono">{[c.provider, c.model].filter(Boolean).join('/') || s.name}</span>
                  <StatusPill machine="span" value={s.status} dense className="ml-auto" />
                </span>
                <span className="flex flex-wrap gap-x-2 text-2xs text-muted-foreground tabular-nums">
                  {c.latencyMs !== undefined ? <span>{duration(c.latencyMs)}</span> : null}
                  {c.skipped ? <span>skipped: not supported</span> : null}
                  {c.inCooldown ? <span>was cooling down</span> : null}
                  {s.error ? <span className="truncate text-danger-text">{s.error}</span> : null}
                </span>
              </button>
            </li>
          );
        })}
      </ol>
    </div>
  );
}

/** The "Model call" section of an llm span. */
export function LlmCallDetails({ span, spans, onSelect }: { span: SpanData; spans: SpanData[]; onSelect: (id: string) => void }) {
  const c = llmCall(span);
  const chain = failoverChain(span, spans);
  return (
    <div className="flex flex-col gap-3" data-gf="llm-call">
      <PropertyList labelWidth="w-24">
        <Property label="Model">
          <span className="font-mono text-xs break-all">{[c.provider, c.model].filter(Boolean).join(' / ') || 'Not recorded'}</span>
        </Property>
        {c.responseModel && c.responseModel !== c.model ? (
          <Property label="Served by">
            <span className="font-mono text-xs break-all">{c.responseModel}</span>
          </Property>
        ) : null}
        {c.modelSpec ? (
          <Property label="Requested">
            <span className="font-mono text-xs break-all">{c.modelSpec}</span>
          </Property>
        ) : null}
        <Property label="Tokens">
          {c.tokensIn !== undefined || c.tokensOut !== undefined ? (
            <Tooltip content={`${count(c.tokensIn ?? 0)} in, ${count(c.tokensOut ?? 0)} out, ${count(c.tokensTotal ?? 0)} total`}>
              <span className="text-xs tabular-nums">
                {tokens(c.tokensIn ?? 0)} in · {tokens(c.tokensOut ?? 0)} out
                {c.tokensTotal !== undefined ? <span className="text-muted-foreground"> · {tokens(c.tokensTotal)} total</span> : null}
              </span>
            </Tooltip>
          ) : (
            <span className="text-xs text-muted-foreground">{span.status === 'running' ? 'Not reported yet' : 'Not reported'}</span>
          )}
        </Property>
        <Property label="Cost">
          {c.costUsd !== undefined && c.costUsd > 0 ? (
            <span className="text-xs tabular-nums">{usd(c.costUsd)}</span>
          ) : (
            <span className="text-xs text-muted-foreground">{c.costUsd === 0 ? 'No price configured' : 'Not reported'}</span>
          )}
        </Property>
        <Property label="Latency">
          <span className="text-xs tabular-nums">{duration(c.latencyMs) ?? 'Unknown'}</span>
        </Property>
        {c.attempt !== undefined ? (
          <Property label="Attempt">
            <span className="text-xs tabular-nums">
              {c.attempt}
              {chain.length > 1 ? ` of ${chain.length}` : ''}
              {c.byok ? <span className="text-muted-foreground"> · your own key</span> : null}
            </span>
          </Property>
        ) : null}
        {c.operation || c.stream ? (
          <Property label="Operation">
            <span className="text-xs">
              {c.operation ?? 'chat'}
              {c.stream && c.operation !== 'stream' ? ', streamed' : ''}
              {c.messages !== undefined ? <span className="text-muted-foreground"> · {c.messages} messages</span> : null}
            </span>
          </Property>
        ) : null}
        {c.finishReason ? (
          <Property label="Finish">
            <span className="font-mono text-xs">{c.finishReason}</span>
          </Property>
        ) : null}
        {c.cooldownUntil ? (
          <Property label="Cooldown">
            <Tooltip content={isoTime(c.cooldownUntil)}>
              <span className="text-xs text-warn-text">Provider cooling down after this failure</span>
            </Tooltip>
          </Property>
        ) : null}
      </PropertyList>
      <Chain span={span} spans={spans} onSelect={onSelect} />
    </div>
  );
}
