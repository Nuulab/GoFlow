/**
 * Text analysis for docs search: tokenizing, stemming, stop words and the
 * domain synonym map. Pure TypeScript with no imports, so the server route,
 * the search dialog and `scripts/eval-search.mjs` all share it.
 *
 * No language model is involved anywhere: a question such as "how do I retry
 * a failed job?" is reduced to the terms that carry meaning (retry, fail, job),
 * each term is stemmed (retries, retrying, retried → retri) and expanded with
 * domain synonyms (job → queue, task), and the index is ranked with BM25.
 */

/* ───────────────────────────── Porter stemmer ───────────────────────────── */

// The original Porter (1980) algorithm. Stems are index keys, not words:
// "queues" → "queue" → "queu", "retrying" → "retri", "environment" → "environ".

const step2: Record<string, string> = {
  ational: 'ate', tional: 'tion', enci: 'ence', anci: 'ance', izer: 'ize', bli: 'ble', alli: 'al',
  entli: 'ent', eli: 'e', ousli: 'ous', ization: 'ize', ation: 'ate', ator: 'ate', alism: 'al',
  iveness: 'ive', fulness: 'ful', ousness: 'ous', aliti: 'al', iviti: 'ive', biliti: 'ble', logi: 'log',
};
const step3: Record<string, string> = { icate: 'ic', ative: '', alize: 'al', iciti: 'ic', ical: 'ic', ful: '', ness: '' };

const cons = '[^aeiou]';
const vow = '[aeiouy]';
const C = `${cons}[^aeiouy]*`;
const V = `${vow}[aeiou]*`;
const mGt0 = new RegExp(`^(${C})?${V}${C}`);
const mEq1 = new RegExp(`^(${C})?${V}${C}(${V})?$`);
const mGt1 = new RegExp(`^(${C})?${V}${C}${V}${C}`);
const hasVowel = new RegExp(`^(${C})?${vow}`);
const cvc = new RegExp(`^${C}${vow}[^aeiouwxy]$`);

const stemCache = new Map<string, string>();

export function stem(word: string): string {
  if (word.length < 3 || /\d/.test(word)) return word;
  const cached = stemCache.get(word);
  if (cached !== undefined) return cached;
  let w = word;
  const firstY = w[0] === 'y';
  if (firstY) w = 'Y' + w.slice(1);
  let m: RegExpExecArray | null;

  // Step 1a
  if ((m = /^(.+?)(ss|i)es$/.exec(w))) w = m[1] + m[2];
  else if ((m = /^(.+?)([^s])s$/.exec(w))) w = m[1] + m[2];

  // Step 1b
  if ((m = /^(.+?)eed$/.exec(w))) {
    if (mGt0.test(m[1])) w = w.slice(0, -1);
  } else if ((m = /^(.+?)(ed|ing)$/.exec(w))) {
    const s = m[1];
    if (hasVowel.test(s)) {
      w = s;
      if (/(at|bl|iz)$/.test(w)) w += 'e';
      else if (/([^aeiouylsz])\1$/.test(w)) w = w.slice(0, -1);
      else if (cvc.test(w)) w += 'e';
    }
  }

  // Step 1c
  if ((m = /^(.+?)y$/.exec(w)) && hasVowel.test(m[1])) w = m[1] + 'i';

  // Step 2
  if ((m = /^(.+?)(ational|tional|enci|anci|izer|bli|alli|entli|eli|ousli|ization|ation|ator|alism|iveness|fulness|ousness|aliti|iviti|biliti|logi)$/.exec(w))) {
    if (mGt0.test(m[1])) w = m[1] + step2[m[2]];
  }

  // Step 3
  if ((m = /^(.+?)(icate|ative|alize|iciti|ical|ful|ness)$/.exec(w))) {
    if (mGt0.test(m[1])) w = m[1] + step3[m[2]];
  }

  // Step 4
  if ((m = /^(.+?)(al|ance|ence|er|ic|able|ible|ant|ement|ment|ent|ou|ism|ate|iti|ous|ive|ize)$/.exec(w))) {
    if (mGt1.test(m[1])) w = m[1];
  } else if ((m = /^(.+?)(s|t)(ion)$/.exec(w))) {
    if (mGt1.test(m[1] + m[2])) w = m[1] + m[2];
  }

  // Step 5
  if ((m = /^(.+?)e$/.exec(w))) {
    const s = m[1];
    if (mGt1.test(s) || (mEq1.test(s) && !cvc.test(s))) w = s;
  }
  if (/ll$/.test(w) && mGt1.test(w)) w = w.slice(0, -1);

  if (firstY) w = 'y' + w.slice(1);
  if (stemCache.size < 50_000) stemCache.set(word, w);
  return w;
}

/* ─────────────────────────────── Stop words ─────────────────────────────── */

// English function words plus the words questions are made of ("how", "can",
// "I", "does", "want", "way"). They never count toward a match.
export const STOP_WORDS = new Set(
  `a about above after again against all also am an and any are aren't as at be because been before being below
  between both but by can cannot could couldn't did didn't do does doesn't doing don't down during each else ever
  every few for from further get gets getting got had hadn't has hasn't have haven't having he her here hers herself
  him himself his how however i i'd i'll i'm i've if in into is isn't it it's its itself just let let's like me might
  more most much must mustn't my myself need needs no nor not now of off often on once one only or other ought our ours
  ourselves out over own possible please same shall she should shouldn't so some such than that that's the their
  theirs them themselves then there there's these they they'd they'll they're they've this those through thus to too
  under until up upon us very via want wants was wasn't way ways we we'd we'll we're we've were weren't what what's
  whatever when where where's whether which while who who's whom whose why will with within without won't would
  wouldn't yes yet you you'd you'll you're you've your yours yourself yourselves
  anyone anything someone something somehow tell explain show know trying try able actually basically really
  example e.g eg etc ie i.e kind sort thing things lot lots happen happens happened happening`
    .split(/\s+/)
    .filter(Boolean),
);

export function isStopWord(word: string): boolean {
  return STOP_WORDS.has(word) || STOP_WORDS.has(word.replace(/'.*$/, ''));
}

/* ──────────────────────────────── Synonyms ──────────────────────────────── */

/**
 * Groups of words and phrases that mean the same thing in these docs. Every
 * member of a group expands to the others at query time (never in the index),
 * at a lower weight than the words the reader typed.
 */
export const SYNONYM_GROUPS: string[][] = [
  ['job', 'queue task', 'background job', 'task'],
  ['queue', 'job queue', 'jobs'],
  ['retry', 'rerun', 're-run', 're-enqueue', 'requeue', 'redeliver', 'attempt', 'backoff'],
  ['fail', 'failure', 'error', 'crash'],
  ['dead letter', 'dlq', 'dead-letter queue'],
  ['keep failing', 'fail repeatedly', 'retries exhausted', 'max retries', 'dead letter', 'dlq'],
  ['env var', 'environment variable', 'env', 'environment'],
  ['auth', 'authentication', 'authenticate', 'api key', 'token', 'credential', 'sign in', 'login', 'password'],
  ['protect', 'secure', 'password', 'lock', 'auth', 'restrict'],
  ['cron', 'schedule', 'scheduler', 'periodic', 'recurring', 'nightly', 'daily', 'hourly'],
  ['night', 'nightly', 'daily', 'cron', 'schedule'],
  ['tracing', 'trace', 'span', 'opentelemetry', 'otel', 'otlp', 'observability'],
  ['jaeger', 'tempo', 'honeycomb', 'otlp'],
  ['monitor', 'metrics', 'prometheus', 'observability'],
  ['llm', 'model', 'provider', 'language model'],
  ['openai', 'gpt', 'chatgpt'],
  ['anthropic', 'claude'],
  ['gemini', 'google'],
  ['ollama', 'local model', 'vllm', 'openai-compatible'],
  ['failover', 'fallback', 'fall back', 'fail over', 'down', 'outage'],
  ['workflow', 'automation', 'pipeline', 'flow'],
  ['users build their own workflows', 'workflow kit', 'embeddable editor', 'automations', 'end user', 'tenant'],
  ['editor', 'builder', 'drag', 'no-code', 'visual'],
  ['approval', 'approve', 'human in the loop', 'hitl', 'review', 'sign off'],
  ['compensation', 'compensate', 'saga', 'undo', 'rollback', 'roll back', 'revert'],
  ['pause', 'suspend', 'wait', 'hook'],
  ['resume', 'continue', 'unpause'],
  ['cancel', 'abort', 'abortsignal', 'stop'],
  ['stream', 'streaming', 'sse', 'server-sent events', 'token by token', 'async iterator'],
  ['memory', 'remember', 'recall', 'forget', 'long-term memory', 'facts'],
  ['conversation', 'chat', 'session', 'history', 'messages'],
  ['tool', 'function calling', 'function call', 'tool call', 'toolkit'],
  ['mcp', 'model context protocol'],
  ['claude desktop', 'claude code', 'cursor', 'codex', 'mcp client'],
  ['webhook', 'callback', 'incoming http', 'http post'],
  ['signature', 'hmac', 'sign', 'verify', 'signed'],
  ['sandbox', 'container', 'isolation', 'untrusted code', 'docker'],
  ['untrusted', 'hostile', 'unsafe', 'safely', 'safe'],
  ['console', 'dashboard', 'web ui', 'admin ui'],
  ['budget', 'cost', 'spend', 'token usage', 'weighted tokens'],
  ['secret', 'credential', 'vault', 'key'],
  ['deploy', 'deployment', 'production', 'host', 'docker compose', 'kubernetes', 'k8s', 'helm'],
  ['kubernetes', 'k8s'],
  ['install', 'installation', 'setup', 'set up', 'get started', 'getting started', 'go get'],
  ['upgrade', 'migrate', 'migration', 'breaking change'],
  ['scale', 'scaling', 'horizontal', 'more workers', 'concurrency', 'throughput'],
  ['concurrent', 'concurrency', 'parallel', 'at once', 'semaphore', 'limit'],
  ['rate limit', 'throttle', 'rate limiter', 'semaphore'],
  ['lock', 'mutex', 'distributed lock'],
  ['cache', 'caching', 'memoize'],
  ['database', 'db', 'postgres', 'postgresql', 'sql'],
  ['redis', 'dragonfly', 'dragonflydb'],
  ['backup', 'back up', 'snapshot', 'persist', 'bgsave'],
  ['sdk', 'client', 'javascript', 'typescript', 'js', 'ts'],
  ['react', 'next.js', 'nextjs', 'vue', 'svelte', 'frontend', 'framework'],
  ['multi-agent', 'several agents', 'multiple agents', 'team', 'supervisor', 'agents work together', 'coordinate'],
  ['typed', 'structured output', 'json schema', 'schema', 'generateobject'],
  ['json output', 'structured output', 'typed object', 'generateobject'],
  ['embedding', 'embeddings', 'vector', 'similarity'],
  ['cli', 'command line', 'command-line', 'terminal', 'goflow command'],
  ['receipt', 'signed receipt', 'attestation'],
  ['offline', 'without a server', 'locally', 'public key'],
  ['priority', 'priorities', 'urgent'],
  ['delay', 'delayed', 'later', 'run at', 'schedule'],
  ['agent', 'react agent', 'assistant'],
  ['playbook', 'stages', 'staged build-out'],
  ['factory', 'software factory', 'mission', 'work order'],
];

/* ─────────────────────────────── Tokenizing ─────────────────────────────── */

export interface Token {
  /** lowercased surface form, e.g. "retries" or "goflow_console_password" */
  surface: string;
  /** stemmed index key */
  term: string;
  /** position among the non-stop tokens; parts of one identifier share it */
  pos: number;
  /** a stop word: kept for display, never indexed or matched */
  stop: boolean;
  /** the whole of a multi-part identifier, next to its parts */
  whole: boolean;
  /** offsets of the raw word in the source text */
  start: number;
  end: number;
}

// A word: letters and digits, joined by single `-`, `_`, `.` or `'` (re-run,
// GOFLOW_API_KEY, next.js, don't). Paths and URLs split on `/`.
const WORD = /[\p{L}\p{N}]+(?:['’._-][\p{L}\p{N}]+)*/gu;

/** Split an identifier into its parts: GOFLOW_API_KEY → goflow api key, DecideMerge → decide merge. */
function splitParts(raw: string): string[] {
  return raw
    .replace(/([a-z\d])([A-Z])/g, '$1 $2')
    .replace(/([A-Z]+)([A-Z][a-z])/g, '$1 $2')
    .split(/[\s._'’-]+/)
    .filter(Boolean)
    .map((p) => p.toLowerCase());
}

const SCREAMING_SNAKE = /^[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+$/;

/**
 * Tokenize text into stemmed terms. An identifier yields its parts and, when
 * it has several, the whole identifier too (`GOFLOW_API_KEY` matches both
 * "api key" and "goflow_api_key").
 *
 * With `index`, a SCREAMING_SNAKE identifier also yields the term "env": in
 * these docs it is an environment variable, so "which env var …" finds it.
 */
export function tokenize(text: string, index = false): Token[] {
  const out: Token[] = [];
  let pos = 0;
  for (const match of text.matchAll(WORD)) {
    const raw = match[0];
    const start = match.index ?? 0;
    const end = start + raw.length;
    const whole = raw.toLowerCase().replace(/’/g, "'");
    if (isStopWord(whole)) {
      out.push({ surface: whole, term: whole, pos, stop: true, whole: false, start, end });
      continue;
    }
    const parts = splitParts(raw);
    const p = pos;
    if (parts.length > 1) {
      const joined = whole.replace(/['.]/g, '');
      out.push({ surface: whole, term: joined.replace(/-/g, ''), pos: p, stop: false, whole: true, start, end });
      if (index && SCREAMING_SNAKE.test(raw)) out.push({ surface: 'env', term: 'env', pos: p, stop: false, whole: true, start, end });
    }
    let i = 0;
    for (const part of parts) {
      const stop = isStopWord(part) && parts.length > 1;
      out.push({ surface: part, term: stem(part), pos: p + i, stop, whole: false, start, end });
      if (!stop) i++;
    }
    pos = p + Math.max(1, i);
  }
  return out;
}

/** The non-stop terms of a text, in order (identifiers as their parts). */
export function terms(text: string): string[] {
  return tokenize(text)
    .filter((t) => !t.stop && !t.whole)
    .map((t) => t.term);
}

/* ───────────────────────────── Query analysis ───────────────────────────── */

export interface Variant {
  /** one term, or the terms of a phrase that must all appear */
  terms: string[];
  /** 1 for what the reader typed, less for synonyms, typos and prefixes */
  weight: number;
  kind: 'exact' | 'synonym' | 'fuzzy' | 'prefix';
}

export interface Concept {
  /** what the reader typed for it */
  label: string;
  variants: Variant[];
}

export interface AnalyzedQuery {
  concepts: Concept[];
  /** consecutive term pairs of the query, for phrase matching */
  bigrams: string[];
  /** the query is a pasted passage rather than a few keywords */
  long: boolean;
  /** the last word may still be being typed */
  partial: string | null;
}

interface SynonymEntry {
  key: string[];
  group: number;
}

/** A phrase's terms; a phrase that loses words to stop words ("fail over", "set up") is left out. */
function phraseTerms(phrase: string): string[] {
  const key = terms(phrase);
  return phrase.trim().split(/\s+/).length > 1 && key.length < 2 ? [] : key;
}

const synonymEntries: SynonymEntry[] = [];
SYNONYM_GROUPS.forEach((group, g) => {
  for (const phrase of group) {
    const key = phraseTerms(phrase);
    if (key.length > 0) synonymEntries.push({ key, group: g });
  }
});
// Longest phrases first, so "dead letter" wins over "letter".
synonymEntries.sort((a, b) => b.key.length - a.key.length);
const groupTerms: string[][][] = SYNONYM_GROUPS.map((group) => group.map(phraseTerms).filter((t) => t.length > 0));

const SYNONYM_WEIGHT = 0.55;

/**
 * Turn a question, keywords or a pasted passage into concepts to match.
 * Each concept is one meaningful word (or a known phrase such as "env var")
 * with its variants: the stem itself and its synonyms.
 */
export function analyzeQuery(query: string): AnalyzedQuery {
  const tokens = tokenize(query).filter((t) => !t.stop);
  const seq = tokens.filter((t) => !t.whole);
  // GOFLOW_API_KEY in a query also matches the identifier as a whole.
  const wholes = new Map<number, Token>();
  for (const t of tokens) if (t.whole) wholes.set(t.start, t);

  const bigrams: string[] = [];
  for (let i = 1; i < seq.length; i++) bigrams.push(`${seq[i - 1].term} ${seq[i].term}`);

  const concepts: Concept[] = [];
  const used = new Set<number>();
  // Known multi-word phrases first ("env var", "dead letter", "rate limit").
  for (const entry of synonymEntries) {
    if (entry.key.length < 2) continue;
    for (let i = 0; i + entry.key.length <= seq.length; i++) {
      let ok = true;
      for (let j = 0; j < entry.key.length; j++) {
        if (used.has(i + j) || seq[i + j].term !== entry.key[j]) {
          ok = false;
          break;
        }
      }
      if (!ok) continue;
      for (let j = 0; j < entry.key.length; j++) used.add(i + j);
      const label = seq.slice(i, i + entry.key.length).map((t) => t.surface).join(' ');
      concepts.push({
        label,
        variants: [
          { terms: entry.key, weight: 1, kind: 'exact' },
          ...expand(entry.group, entry.key),
        ],
      });
    }
  }
  seq.forEach((t, i) => {
    if (used.has(i)) return;
    const variants: Variant[] = [{ terms: [t.term], weight: 1, kind: 'exact' }];
    const whole = wholes.get(t.start);
    const first = whole && !seq.some((o, j) => j < i && o.start === t.start);
    if (whole && first) variants.push({ terms: [whole.term], weight: 1.2, kind: 'exact' });
    for (const entry of synonymEntries) {
      if (entry.key.length === 1 && entry.key[0] === t.term) variants.push(...expand(entry.group, entry.key));
    }
    concepts.push({ label: t.surface, variants: dedupe(variants) });
  });

  // Keep concepts in query order.
  const order = (c: Concept) => query.toLowerCase().indexOf(c.label.split(' ')[0]);
  concepts.sort((a, b) => order(a) - order(b));

  const trimmed = query.replace(/\s+$/, '');
  const lastRaw = /[\p{L}\p{N}_-]+$/u.exec(trimmed)?.[0]?.toLowerCase() ?? null;
  const partial = lastRaw && trimmed.length === query.length && lastRaw.length >= 3 && !isStopWord(lastRaw) ? lastRaw : null;

  return { concepts: dedupeConcepts(concepts), bigrams, long: seq.length > 14, partial };
}

function expand(group: number, self: string[]): Variant[] {
  const selfKey = self.join(' ');
  const out: Variant[] = [];
  for (const t of groupTerms[group]) {
    if (t.join(' ') === selfKey) continue;
    out.push({ terms: t, weight: SYNONYM_WEIGHT, kind: 'synonym' });
  }
  return out;
}

function dedupe(variants: Variant[]): Variant[] {
  const best = new Map<string, Variant>();
  for (const v of variants) {
    const key = v.terms.join(' ');
    const prev = best.get(key);
    if (!prev || prev.weight < v.weight) best.set(key, v);
  }
  return [...best.values()];
}

function dedupeConcepts(concepts: Concept[]): Concept[] {
  const seen = new Set<string>();
  return concepts.filter((c) => {
    const key = c.variants[0].terms.join(' ');
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}

/* ──────────────────────────── Edit distance ─────────────────────────────── */

/** Optimal string alignment distance (Levenshtein plus adjacent swaps), capped at `max + 1`. */
export function editDistance(a: string, b: string, max: number): number {
  if (Math.abs(a.length - b.length) > max) return max + 1;
  const n = b.length;
  let prev2 = new Array<number>(n + 1).fill(0);
  let prev = Array.from({ length: n + 1 }, (_, j) => j);
  let cur = new Array<number>(n + 1).fill(0);
  for (let i = 1; i <= a.length; i++) {
    cur[0] = i;
    let rowMin = cur[0];
    for (let j = 1; j <= n; j++) {
      const cost = a[i - 1] === b[j - 1] ? 0 : 1;
      let v = Math.min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + cost);
      if (i > 1 && j > 1 && a[i - 1] === b[j - 2] && a[i - 2] === b[j - 1]) v = Math.min(v, prev2[j - 2] + 1);
      cur[j] = v;
      if (v < rowMin) rowMin = v;
    }
    if (rowMin > max) return max + 1;
    [prev2, prev, cur] = [prev, cur, prev2];
  }
  return prev[n];
}
