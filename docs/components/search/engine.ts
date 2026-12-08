/**
 * Docs search without a language model: BM25F over every paragraph, list
 * item, table row, heading and code block, with coverage-based ranking,
 * phrase and heading boosts, typo tolerance and domain synonyms.
 *
 * `createSearchIndex(pages)` builds the index once; `index.search(query)`
 * returns results in fumadocs' `SortedResult` shape (a page, then its best
 * sections), with the matched words wrapped in `<mark>`.
 *
 * Pure TypeScript and no dependencies, so the API route and
 * `scripts/eval-search.mjs` run the exact same code.
 */
import { analyzeQuery, editDistance, stem, tokenize, type AnalyzedQuery, type Concept, type Variant } from './analyzer';

/* ────────────────────────────────── Types ────────────────────────────────── */

export interface StructuredData {
  headings: { id: string; content: string }[];
  contents: { heading?: string; content: string; table?: string }[];
}

export interface SearchPageInput {
  url: string;
  title: string;
  description?: string;
  breadcrumbs?: string[];
  structuredData: StructuredData;
  /**
   * The page's Markdown/MDX source, when available. Code blocks and the
   * string props of components (TypeTable rows, card descriptions), which
   * structured data leaves out, are indexed from it.
   */
  source?: string;
}

/** fumadocs' SortedResult, the shape its search dialog reads. */
export interface SearchResult {
  id: string;
  type: 'page' | 'heading' | 'text';
  content: string;
  url: string;
  breadcrumbs?: string[];
  table?: string;
}

export interface SearchOptions {
  /** maximum number of pages (default 8) */
  pages?: number;
  /** maximum number of sections under each page (default 3) */
  sections?: number;
  /** maximum number of result items in total */
  limit?: number;
}

export interface RankedPage {
  url: string;
  title: string;
  score: number;
}

export interface SearchIndex {
  search(query: string, options?: SearchOptions): SearchResult[];
  /** pages in rank order with their scores, for evaluation and debugging */
  rank(query: string, limit?: number): RankedPage[];
  readonly stats: { pages: number; records: number; terms: number };
}

type RecordType = 'page' | 'heading' | 'text' | 'code' | 'prop';

interface Rec {
  page: number;
  type: RecordType;
  /** Markdown shown in results */
  content: string;
  url: string;
  table?: string;
  /** the terms of the section heading above it */
  section: Set<string>;
  tf: Map<string, number>;
  positions: Map<string, number[]>;
  len: number;
}

interface Page {
  url: string;
  title: string;
  breadcrumbs?: string[];
  titleTerms: Set<string>;
  records: number[];
  /** term frequencies over the whole page, for document-level BM25 */
  tf: Map<string, number>;
  len: number;
}

/* ──────────────────────────────── Tuning ─────────────────────────────────── */

const K1 = 1.2;
const B = 0.75;
/** extra term frequency for a term in the section heading / the page title */
const W_SECTION = 0.8;
const W_TITLE = 1.1;
const TYPE_BOOST: Record<RecordType, number> = { page: 1.15, heading: 1.05, text: 1, prop: 0.95, code: 0.5 };
/** weight of the document-level score against the best passages */
const W_DOCUMENT = 1;
/** a pasted passage keeps only its most distinctive terms */
const LONG_QUERY_TERMS = 12;
const FUZZY_WEIGHT = [1, 0.75, 0.5];
const PREFIX_WEIGHT = 0.7;

/* ─────────────────────────────── Building ────────────────────────────────── */

export function createSearchIndex(inputs: SearchPageInput[]): SearchIndex {
  const pages: Page[] = [];
  const records: Rec[] = [];
  const postings = new Map<string, number[]>();
  /** surface word → { stem, count }, for typo tolerance and prefixes */
  const surfaces = new Map<string, { term: string; count: number }>();

  const add = (page: number, type: RecordType, content: string, url: string, sectionText: string, table?: string, text = content) => {
    const tf = new Map<string, number>();
    const positions = new Map<string, number[]>();
    let len = 0;
    for (const t of tokenize(text, true)) {
      if (t.stop) continue;
      tf.set(t.term, (tf.get(t.term) ?? 0) + 1);
      let p = positions.get(t.term);
      if (!p) positions.set(t.term, (p = []));
      p.push(t.pos);
      if (!t.whole) len++;
      if (!t.whole && t.surface.length >= 3 && !/^\d+$/.test(t.surface)) {
        const s = surfaces.get(t.surface);
        if (s) s.count++;
        else surfaces.set(t.surface, { term: t.term, count: 1 });
      }
    }
    if (len === 0) return;
    const id = records.length;
    records.push({ page, type, content, url, table, section: termSet(sectionText), tf, positions, len });
    pages[page].records.push(id);
    const pg = pages[page];
    // Code counts half toward what a page is about.
    const share = type === 'code' ? 0.5 : 1;
    pg.len += len * share;
    for (const [term, n] of tf) {
      let list = postings.get(term);
      if (!list) postings.set(term, (list = []));
      list.push(id);
      pg.tf.set(term, (pg.tf.get(term) ?? 0) + n * share);
    }
  };

  inputs.forEach((input, p) => {
    pages.push({ url: input.url, title: input.title, breadcrumbs: input.breadcrumbs, titleTerms: termSet(input.title), records: [], tf: new Map(), len: 0 });
    const data = input.structuredData;
    const headingText = new Map(data.headings.map((h) => [h.id, h.content]));
    const pageText = [input.title, input.description].filter(Boolean).join('. ');
    add(p, 'page', input.title, input.url, input.title, undefined, pageText);
    for (const h of data.headings) add(p, 'heading', h.content, `${input.url}#${h.id}`, h.content);
    const seen = new Set<string>();
    for (const c of data.contents) {
      if (c.content === input.description) continue;
      seen.add(normalize(c.content));
      const url = c.heading ? `${input.url}#${c.heading}` : input.url;
      add(p, 'text', c.content, url, (c.heading && headingText.get(c.heading)) ?? '', c.table, plain(c.content));
    }
    if (input.source) {
      for (const extra of extractExtras(input.source, data.headings)) {
        if (seen.has(normalize(extra.content))) continue;
        const url = extra.heading ? `${input.url}#${extra.heading}` : input.url;
        add(p, extra.type, extra.content, url, (extra.heading && headingText.get(extra.heading)) ?? '', undefined, extra.text);
      }
    }
  });

  const N = records.length;
  const avgLen = records.reduce((s, r) => s + r.len, 0) / Math.max(1, N);
  const idfCache = new Map<string, number>();
  const idf = (term: string) => {
    let v = idfCache.get(term);
    if (v === undefined) {
      const df = postings.get(term)?.length ?? 0;
      v = df === 0 ? 0 : Math.log(1 + (N - df + 0.5) / (df + 0.5));
      idfCache.set(term, v);
    }
    return v;
  };
  const surfaceList = [...surfaces.entries()];
  const avgPageLen = pages.reduce((s, p) => s + p.len, 0) / Math.max(1, pages.length);
  const pageDf = new Map<string, number>();
  for (const p of pages) for (const term of new Set([...p.tf.keys(), ...p.titleTerms])) pageDf.set(term, (pageDf.get(term) ?? 0) + 1);
  const pageIdf = (term: string) => {
    const df = pageDf.get(term) ?? 0;
    return df === 0 ? 0 : Math.log(1 + (pages.length - df + 0.5) / (df + 0.5));
  };

  /** Document-level BM25F: how much the page as a whole is about a term. */
  function pageTermScore(term: string, p: Page): number {
    const tf = p.tf.get(term) ?? 0;
    const inTitle = p.titleTerms.has(term) ? 1 : 0;
    if (tf === 0 && inTitle === 0) return 0;
    const norm = tf / (1 - B + (B * p.len) / avgPageLen) + 2 * W_TITLE * inTitle;
    return pageIdf(term) * ((norm * (K1 + 1)) / (norm + K1));
  }

  function pageVariantScore(v: Variant, p: Page): number {
    let sum = 0;
    for (const t of v.terms) {
      const s = pageTermScore(t, p);
      if (s === 0) return 0;
      sum += s;
    }
    return (v.weight * sum) / Math.sqrt(v.terms.length);
  }

  /** BM25F: content frequency normalized by length, plus the section heading and page title fields. */
  function termScore(term: string, r: Rec): number {
    const tf = r.tf.get(term) ?? 0;
    const inSection = r.section.has(term) ? 1 : 0;
    const inTitle = pages[r.page].titleTerms.has(term) ? 1 : 0;
    if (tf === 0 && inSection === 0 && inTitle === 0) return 0;
    const norm = tf / (1 - B + (B * r.len) / avgLen) + W_SECTION * inSection + W_TITLE * inTitle;
    // A term only in the title or heading still counts, but less than one in the text.
    const contentFactor = tf > 0 ? 1 : 0.45;
    return contentFactor * idf(term) * ((norm * (K1 + 1)) / (norm + K1));
  }

  function variantScore(v: Variant, r: Rec): number {
    if (v.terms.length === 1) return v.weight * termScore(v.terms[0], r);
    // A phrase variant needs every term; adjacent terms score higher.
    let sum = 0;
    for (const t of v.terms) {
      const s = termScore(t, r);
      if (s === 0) return 0;
      sum += s;
    }
    const adjacent = phraseIn(v.terms, r) ? 1.25 : 0.8;
    return (v.weight * adjacent * sum) / Math.sqrt(v.terms.length);
  }

  function phraseIn(terms: string[], r: Rec): boolean {
    const first = r.positions.get(terms[0]);
    if (!first) return false;
    return first.some((p) => terms.every((t, i) => r.positions.get(t)?.some((q) => q > p && q - p <= i + 1) ?? i === 0));
  }

  function variantIdf(v: Variant): number {
    let s = 0;
    for (const t of v.terms) s += idf(t);
    return (s / v.terms.length) * v.weight;
  }

  /** Add typo and prefix variants, drop variants absent from the index, weight each concept by its rarity. */
  function resolve(q: AnalyzedQuery) {
    const out: { concept: Concept; weight: number }[] = [];
    q.concepts.forEach((concept, i) => {
      const variants = concept.variants.filter((v) => v.terms.every((t) => postings.has(t)));
      const exact = concept.variants.find((v) => v.kind === 'exact')!;
      const single = exact.terms.length === 1 && concept.label.indexOf(' ') < 0;
      const isLast = i === q.concepts.length - 1;
      if (single && !q.long && !postings.has(exact.terms[0])) {
        variants.push(...fuzzy(concept.label));
      }
      if (single && isLast && q.partial && q.partial === concept.label && !surfaces.has(q.partial)) {
        variants.push(...prefix(q.partial));
      }
      if (variants.length === 0) {
        out.push({ concept: { ...concept, variants: [] }, weight: 0 });
        return;
      }
      const weight = Math.max(...variants.map(variantIdf));
      out.push({ concept: { ...concept, variants: dedupeVariants(variants) }, weight });
    });
    let kept = out;
    if (q.long) {
      kept = [...out]
        .filter((c) => c.weight > 0)
        .sort((a, b) => b.weight - a.weight)
        .slice(0, LONG_QUERY_TERMS);
    }
    return kept;
  }

  function fuzzy(word: string): Variant[] {
    if (word.length < 4) return [];
    const max = word.length >= 8 ? 2 : 1;
    const found: { term: string; d: number; count: number }[] = [];
    for (const [surface, { term, count }] of surfaceList) {
      if (Math.abs(surface.length - word.length) > max) continue;
      const d = editDistance(word, surface, max);
      if (d <= max) found.push({ term, d, count });
    }
    found.sort((a, b) => a.d - b.d || b.count - a.count);
    const out: Variant[] = [];
    const seen = new Set<string>();
    for (const f of found) {
      if (seen.has(f.term)) continue;
      seen.add(f.term);
      out.push({ terms: [f.term], weight: FUZZY_WEIGHT[f.d], kind: 'fuzzy' });
      if (out.length >= 3) break;
    }
    return out;
  }

  function prefix(word: string): Variant[] {
    const found = surfaceList.filter(([s]) => s.startsWith(word) && s !== word).sort((a, b) => b[1].count - a[1].count);
    const out: Variant[] = [];
    const seen = new Set<string>();
    for (const [, { term }] of found) {
      if (seen.has(term)) continue;
      seen.add(term);
      out.push({ terms: [term], weight: PREFIX_WEIGHT, kind: 'prefix' });
      if (out.length >= 6) break;
    }
    return out;
  }

  /* ──────────────────────────────── Ranking ──────────────────────────────── */

  interface Scored {
    rec: number;
    score: number;
    perConcept: Float64Array;
    matched: Set<string>;
  }

  function scoreAll(query: string) {
    const q = analyzeQuery(query);
    const concepts = resolve(q);
    const totalWeight = concepts.reduce((s, c) => s + c.weight, 0);
    if (totalWeight === 0) return null;

    const candidates = new Set<number>();
    for (const { concept } of concepts)
      for (const v of concept.variants) for (const t of v.terms) for (const id of postings.get(t) ?? []) candidates.add(id);
    // Pages whose title matches are candidates through their page record.
    for (let p = 0; p < pages.length; p++) {
      if (concepts.some(({ concept }) => concept.variants.some((v) => v.terms.every((t) => pages[p].titleTerms.has(t)))))
        candidates.add(pages[p].records[0]);
    }

    const bigrams = q.bigrams.map((b) => b.split(' '));
    const scored: Scored[] = [];
    for (const id of candidates) {
      const r = records[id];
      const perConcept = new Float64Array(concepts.length);
      const matched = new Set<string>();
      let sum = 0;
      let covered = 0;
      concepts.forEach(({ concept, weight }, i) => {
        let best = 0;
        for (const v of concept.variants) best = Math.max(best, variantScore(v, r));
        perConcept[i] = best;
        if (best > 0) {
          sum += best;
          covered += weight;
          for (const v of concept.variants) if (variantScore(v, r) > 0) for (const t of v.terms) matched.add(t);
        }
      });
      if (sum === 0) continue;
      const coverage = covered / totalWeight;
      let phrase = 0;
      if (bigrams.length > 0) {
        let hits = 0;
        for (const [a, b] of bigrams) if (phraseIn([a, b], r)) hits++;
        phrase = hits / bigrams.length;
      }
      const phraseBoost = 1 + (q.long ? 2.5 : 0.6) * phrase;
      const score = sum * Math.pow(coverage, 2) * phraseBoost * TYPE_BOOST[r.type];
      scored.push({ rec: id, score, perConcept, matched });
    }

    // Pages: the best section, a little of the next ones, and how much of
    // the query the page as a whole covers.
    const byPage = new Map<number, Scored[]>();
    for (const s of scored) {
      const p = records[s.rec].page;
      let list = byPage.get(p);
      if (!list) byPage.set(p, (list = []));
      list.push(s);
    }
    const ranked: { page: number; score: number; sections: Scored[] }[] = [];
    for (const [p, list] of byPage) {
      list.sort((a, b) => b.score - a.score);
      const best = new Float64Array(concepts.length);
      for (const s of list) for (let i = 0; i < best.length; i++) best[i] = Math.max(best[i], s.perConcept[i]);
      let docSum = 0;
      let pageCovered = 0;
      concepts.forEach(({ concept, weight }, i) => {
        let doc = 0;
        for (const v of concept.variants) doc = Math.max(doc, pageVariantScore(v, pages[p]));
        docSum += doc;
        if (best[i] > 0) pageCovered += weight;
      });
      const pageCoverage = pageCovered / totalWeight;
      const top = list[0].score + 0.25 * (list[1]?.score ?? 0) + 0.1 * (list[2]?.score ?? 0);
      const score = top + W_DOCUMENT * docSum * Math.pow(pageCoverage, 2);
      ranked.push({ page: p, score, sections: list });
    }
    ranked.sort((a, b) => b.score - a.score);
    return { ranked, q };
  }

  /* ─────────────────────────────── Results ───────────────────────────────── */

  function search(query: string, options: SearchOptions = {}): SearchResult[] {
    const { pages: maxPages = 8, sections: maxSections = 3, limit = 60 } = options;
    const result = scoreAll(query);
    if (!result) return [];
    const out: SearchResult[] = [];
    for (const { page: p, sections } of result.ranked.slice(0, maxPages)) {
      const page = pages[p];
      const titleMatched = new Set<string>();
      for (const s of sections) for (const t of s.matched) if (page.titleTerms.has(t)) titleMatched.add(t);
      out.push({ id: page.url, type: 'page', content: highlight(page.title, titleMatched), url: page.url, breadcrumbs: page.breadcrumbs });
      const top = sections[0].score;
      let n = 0;
      const usedUrls = new Set<string>();
      for (const s of sections) {
        if (n >= maxSections || s.score < top * 0.3) break;
        const r = records[s.rec];
        if (r.type === 'page') continue;
        // One heading hit per section is enough when a paragraph under it matched too.
        if (r.type === 'heading' && usedUrls.has(r.url)) continue;
        usedUrls.add(r.url);
        out.push({
          id: `${page.url}#${s.rec}`,
          type: r.type === 'heading' ? 'heading' : 'text',
          content: snippet(r, s.matched),
          url: r.url,
          ...(r.table ? { table: `${page.url}:${r.table}` } : {}),
        });
        n++;
      }
      if (out.length >= limit) break;
    }
    return out.slice(0, limit);
  }

  function rank(query: string, limit = 10): RankedPage[] {
    const result = scoreAll(query);
    if (!result) return [];
    return result.ranked.slice(0, limit).map((r) => ({ url: pages[r.page].url, title: pages[r.page].title, score: r.score }));
  }

  return {
    search,
    rank,
    stats: { pages: pages.length, records: records.length, terms: postings.size },
  };
}

/* ─────────────────────────────── Snippets ────────────────────────────────── */

const SNIPPET_CHARS = 280;

function snippet(r: Rec, matched: Set<string>): string {
  if (r.type === 'code') return codeSnippet(r.content, matched);
  if (r.table || r.type === 'heading') return highlight(r.content, matched);
  let text = r.content;
  if (text.length > SNIPPET_CHARS) text = bestWindow(text, matched);
  return highlight(text, matched);
}

/** The run of sentences with the most matched terms, within the snippet length. */
function bestWindow(text: string, matched: Set<string>): string {
  const sentences = text.match(/[^.!?]+(?:[.!?]+(?=\s|$)|$)\s*/g) ?? [text];
  const scores = sentences.map((s) => tokenize(s).filter((t) => !t.stop && matched.has(t.term)).length);
  let best = 0;
  let bestScore = -1;
  for (let i = 0; i < sentences.length; i++) {
    let len = 0;
    let score = 0;
    for (let j = i; j < sentences.length && len + sentences[j].length <= SNIPPET_CHARS * 1.2; j++) {
      len += sentences[j].length;
      score += scores[j];
    }
    if (score > bestScore) {
      bestScore = score;
      best = i;
    }
  }
  let out = '';
  for (let j = best; j < sentences.length && (out.length === 0 || out.length + sentences[j].length <= SNIPPET_CHARS * 1.2); j++)
    out += sentences[j];
  out = out.trim();
  if (out.length > SNIPPET_CHARS * 1.3) out = out.slice(0, SNIPPET_CHARS).replace(/\s+\S*$/, '') + ' …';
  // Don't leave an inline code span or bold open after cutting.
  if ((out.match(/`/g)?.length ?? 0) % 2 === 1) out += '`';
  if ((out.match(/\*\*/g)?.length ?? 0) % 2 === 1) out += '**';
  return (best > 0 ? '… ' : '') + out + (best + 1 < sentences.length && !out.endsWith('…') ? ' …' : '');
}

/**
 * Wrap words whose stem matched in `<mark>`. Inline code spans are marked as
 * a whole; HTML/JSX tags are left alone.
 */
export function highlight(markdown: string, matched: Set<string>): string {
  if (matched.size === 0) return markdown;
  const hit = (text: string) => tokenize(text).some((t) => !t.stop && matched.has(t.term));
  let out = '';
  // code spans, tags, then plain text
  const re = /(`+)([\s\S]*?)\1|<\/?[A-Za-z][^>]*>/g;
  let last = 0;
  for (const m of markdown.matchAll(re)) {
    out += markText(markdown.slice(last, m.index), matched);
    out += m[1] && hit(m[2]) ? `<mark>${m[0]}</mark>` : m[0];
    last = (m.index ?? 0) + m[0].length;
  }
  out += markText(markdown.slice(last), matched);
  return out;
}

function markText(text: string, matched: Set<string>): string {
  if (!text) return text;
  const marks: [number, number][] = [];
  for (const t of tokenize(text)) {
    if (t.stop || !matched.has(t.term)) continue;
    const prev = marks[marks.length - 1];
    if (prev && prev[0] === t.start) continue;
    marks.push([t.start, t.end]);
  }
  if (marks.length === 0) return text;
  let out = '';
  let last = 0;
  for (const [s, e] of marks) {
    out += text.slice(last, s) + '<mark>' + text.slice(s, e) + '</mark>';
    last = e;
  }
  return out + text.slice(last);
}

function escapeHtml(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

/** Up to four lines of a code block around its matches, as HTML so matches can be marked. */
function codeSnippet(code: string, matched: Set<string>): string {
  const lines = code.split('\n');
  const hits = lines.map((l) => tokenize(l).filter((t) => !t.stop && matched.has(t.term)).length);
  let start = hits.findIndex((h) => h > 0);
  if (start < 0) start = 0;
  let bestSum = -1;
  for (let i = 0; i < lines.length; i++) {
    const sum = hits.slice(i, i + 4).reduce((a, b) => a + b, 0);
    if (sum > bestSum) {
      bestSum = sum;
      start = i;
    }
  }
  const body = lines
    .slice(start, start + 4)
    .map((line) => {
      const clipped = line.length > 120 ? line.slice(0, 117) + '…' : line;
      const marks: [number, number][] = [];
      for (const t of tokenize(clipped)) if (!t.stop && matched.has(t.term) && marks.at(-1)?.[0] !== t.start) marks.push([t.start, t.end]);
      let out = '';
      let last = 0;
      for (const [s, e] of marks) {
        out += escapeHtml(clipped.slice(last, s)) + '<mark>' + escapeHtml(clipped.slice(s, e)) + '</mark>';
        last = e;
      }
      return out + escapeHtml(clipped.slice(last));
    })
    .join('\n');
  return `<pre><code>${body}</code></pre>`;
}

/* ──────────────────────────────── Helpers ────────────────────────────────── */

function termSet(text: string): Set<string> {
  const set = new Set<string>();
  for (const t of tokenize(text)) if (!t.stop) set.add(t.term);
  return set;
}

function normalize(s: string): string {
  return s.replace(/\s+/g, ' ').trim().toLowerCase();
}

/** Markdown to the text that is indexed: link targets, tags and table pipes go. */
function plain(markdown: string): string {
  return markdown
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/<\/?[A-Za-z][^>]*>/g, ' ')
    .replace(/\|/g, ' ');
}

function dedupeVariants(variants: Variant[]): Variant[] {
  const best = new Map<string, Variant>();
  for (const v of variants) {
    const key = v.terms.join(' ');
    const prev = best.get(key);
    if (!prev || prev.weight < v.weight) best.set(key, v);
  }
  return [...best.values()];
}

interface Extra {
  type: 'code' | 'prop';
  heading?: string;
  content: string;
  text: string;
}

/**
 * What structured data leaves out: fenced code blocks, and prose in
 * component props (`description: '…'` in a TypeTable, `description="…"` on a
 * Card). Each is attached to the heading above it.
 */
export function extractExtras(source: string, headings: { id: string; content: string }[]): Extra[] {
  const body = source.replace(/^---\n[\s\S]*?\n---\n/, '');
  const ids = new Map<string, string>();
  for (const h of headings) ids.set(normalize(stripMd(h.content)), h.id);
  const out: Extra[] = [];
  let heading: string | undefined;
  const lines = body.split('\n');
  let inCode = false;
  let fence = '';
  let codeLang = '';
  let code: string[] = [];
  let prose: string[] = [];
  const flushProse = () => {
    const text = prose.join('\n');
    prose = [];
    // TypeTable rows: KEY: { …, description: '…' }
    for (const m of text.matchAll(/["']?([A-Za-z_][\w.-]*)["']?\s*:\s*\{[^{}]*?["']?description["']?\s*:\s*(['"`])((?:\\.|(?!\2)[^\\])*?)\2/g)) {
      const content = `\`${m[1]}\`: ${m[3].replace(/\\(['"`])/g, '$1')}`;
      out.push({ type: 'prop', heading, content, text: `${m[1]} ${m[3]}` });
    }
    // description="…" / title="…" props of other components
    for (const m of text.matchAll(/<[A-Z][\w.]*\b[^>]*?\bdescription=(["'])((?:(?!\1).){20,}?)\1/g)) {
      const title = /\btitle=(["'])((?:(?!\1).)*?)\1/.exec(m[0])?.[2];
      const content = title ? `**${title}**: ${m[2]}` : m[2];
      out.push({ type: 'prop', heading, content, text: content });
    }
  };
  for (const line of lines) {
    const fenceMatch = /^\s*(`{3,}|~{3,})/.exec(line);
    if (inCode) {
      if (fenceMatch && fenceMatch[1][0] === fence[0] && fenceMatch[1].length >= fence.length && line.trim() === fenceMatch[1]) {
        inCode = false;
        const text = code.join('\n').trim();
        if (text && !/^(mermaid)/.test(codeLang)) out.push({ type: 'code', heading, content: text, text });
        code = [];
      } else code.push(line.replace(/^\s{0,4}/, ''));
      continue;
    }
    if (fenceMatch) {
      flushProse();
      inCode = true;
      fence = fenceMatch[1];
      codeLang = line.trim().slice(fence.length).trim();
      continue;
    }
    const h = /^(#{1,6})\s+(.+?)\s*(?:\[#[^\]]+\])?\s*$/.exec(line);
    if (h) {
      flushProse();
      heading = ids.get(normalize(stripMd(h[2]))) ?? heading;
      continue;
    }
    prose.push(line);
  }
  flushProse();
  return out;
}
function stripMd(s: string): string {
  return s.replace(/[`*_]/g, '').replace(/\[([^\]]*)\]\([^)]*\)/g, '$1');
}

export { stem };
