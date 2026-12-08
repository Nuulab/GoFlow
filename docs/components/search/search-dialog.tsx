'use client';

import { useMemo } from 'react';
import { useFetchSearch } from 'fumadocs-core/search/client/fetch';
import {
  SearchDialog,
  SearchDialogClose,
  SearchDialogContent,
  SearchDialogFooter,
  SearchDialogHeader,
  SearchDialogIcon,
  SearchDialogInput,
  SearchDialogList,
  SearchDialogOverlay,
  type SharedProps,
} from 'fumadocs-ui/components/dialog/search';
import { analyzeQuery } from './analyzer';

const EXAMPLES = ['how do I retry a failed job?', 'what env var protects the console', 'cron schedule for a workflow'];

/**
 * The docs search dialog: fumadocs' dialog over `/api/search`, which ranks
 * questions and pasted passages without an AI model. The server marks the
 * matched words (stems, synonyms and typo corrections included), so the
 * dialog's own query highlighting, which would mark "how", "do" and every
 * "i", is turned off. The footer shows the terms the query was reduced to.
 */
export default function DocsSearchDialog(props: SharedProps) {
  const search = useFetchSearch({ delayMs: 120 });
  const data = useMemo(() => (search.data ? { ...search.data, query: '' } : undefined), [search.data]);
  const concepts = useMemo(() => (search.search.trim() ? analyzeQuery(search.search).concepts.map((c) => c.label) : []), [search.search]);

  return (
    <SearchDialog {...props} {...search} data={data}>
      <SearchDialogOverlay />
      <SearchDialogContent>
        <SearchDialogHeader>
          <SearchDialogIcon />
          <SearchDialogInput placeholder="Search, ask a question, or paste a sentence" />
          <SearchDialogClose />
        </SearchDialogHeader>
        <SearchDialogList />
        <SearchDialogFooter className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs text-fd-muted-foreground">
          {concepts.length > 0 ? (
            <p className="flex min-w-0 flex-1 flex-wrap items-center gap-1" aria-live="polite">
              <span className="me-0.5">Matching</span>
              {concepts.slice(0, 12).map((label) => (
                <span key={label} className="rounded border bg-fd-card px-1.5 py-px font-mono text-[11px] text-fd-card-foreground">
                  {label}
                </span>
              ))}
              {concepts.length > 12 && <span>+{concepts.length - 12}</span>}
            </p>
          ) : (
            <p className="flex min-w-0 flex-1 flex-wrap items-center gap-1">
              <span className="me-0.5">Try</span>
              {EXAMPLES.map((example) => (
                <button
                  key={example}
                  type="button"
                  onClick={() => search.onSearchChange(example)}
                  className="rounded border bg-fd-card px-1.5 py-px text-fd-card-foreground transition-colors hover:bg-fd-accent hover:text-fd-accent-foreground"
                >
                  {example}
                </button>
              ))}
            </p>
          )}
          <span className="ms-auto shrink-0">Keyword search · stems, synonyms, typos</span>
        </SearchDialogFooter>
      </SearchDialogContent>
    </SearchDialog>
  );
}
