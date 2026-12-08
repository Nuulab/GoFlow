import { cn } from '@/lib/cn';
import { features, frameworks, type Cell, type Framework, type Support } from '@/lib/compare-data';

/*
 * "How GoFlow compares": a verified feature matrix. Server component; no
 * client JavaScript. Data: lib/compare-data.ts.
 */

const COMPARE_DATA_URL = 'https://github.com/nuulab/goflow/blob/main/docs/lib/compare-data.ts';

export function Comparison() {
  return (
    <section id="compare" aria-labelledby="compare-title" className="px-6 py-24">
      <div className="mx-auto max-w-2xl text-center">
        <p className="text-flow font-mono text-xs font-medium tracking-wider uppercase">Compare</p>
        <h2 id="compare-title" className="mt-3 text-3xl font-semibold tracking-tight text-balance sm:text-4xl">
          How GoFlow compares
        </h2>
        <p className="mt-4 leading-relaxed text-pretty text-fd-muted-foreground">
          Every cell below links back to official docs or source code. Where we couldn&apos;t verify something, we say
          so.
        </p>
      </div>

      <FeatureMatrix />
    </section>
  );
}

/* ───────────────────────── Feature matrix ───────────────────────── */

function FeatureMatrix() {
  const verifiedOn = frameworks[0]?.verifiedOn;
  return (
    <div className="mx-auto mt-12 max-w-6xl">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-x-6 gap-y-2 text-xs text-fd-muted-foreground">
        <Legend />
        <p className="sm:hidden">Swipe to see every framework →</p>
      </div>

      <div className="overflow-hidden rounded-3xl border bg-fd-card">
        <div
          role="region"
          aria-label="Feature comparison table (scrolls sideways)"
          tabIndex={0}
          className="relative overflow-x-auto overscroll-x-contain"
        >
          <table className="w-max min-w-full border-separate border-spacing-0 text-left text-sm">
            <caption className="sr-only">
              Feature comparison of GoFlow and other AI agent and workflow frameworks, verified {verifiedOn}.
            </caption>
            <thead>
              <tr>
                <th
                  scope="col"
                  className="sticky left-0 z-20 w-40 min-w-40 border-r border-b bg-fd-card px-4 py-4 align-bottom text-xs font-medium text-fd-muted-foreground sm:w-52 sm:min-w-52"
                >
                  Feature
                </th>
                {frameworks.map((fw) => (
                  <FrameworkHeader key={fw.id} fw={fw} />
                ))}
              </tr>
            </thead>
            <tbody>
              <TextRow label="Language" values={frameworks.map((f) => f.language)} />
              <TextRow label="License" values={frameworks.map((f) => f.license)} />
              {features.map((feature) => (
                <tr key={feature.id}>
                  <th
                    scope="row"
                    className="sticky left-0 z-10 border-r border-b bg-fd-card px-4 py-3 align-top font-normal"
                  >
                    <span className="block font-medium text-fd-foreground">{feature.label}</span>
                    <span className="mt-0.5 hidden text-xs leading-snug text-fd-muted-foreground sm:block">
                      {feature.description}
                    </span>
                  </th>
                  {frameworks.map((fw) => (
                    <MatrixCell key={fw.id} cell={fw.cells[feature.id]} highlight={fw.highlight} />
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      <details className="group mt-4 rounded-2xl border bg-fd-card/50 px-5 py-3 text-xs text-fd-muted-foreground">
        <summary className="cursor-pointer list-none font-medium text-fd-foreground marker:hidden [&::-webkit-details-marker]:hidden">
          <span className="inline-flex items-center gap-1.5">
            Sources and verification
            <span aria-hidden className="transition group-open:rotate-90">
              ›
            </span>
          </span>
        </summary>
        <p className="mt-3 leading-relaxed">
          Checked against official docs and repositories on {verifiedOn}. GoFlow cells are checked against this
          repository&apos;s code. &ldquo;Partial&rdquo; means the capability exists with the limit shown, or only in a
          separate or commercial product. Spotted an error?{' '}
          <a className="underline underline-offset-2 hover:text-fd-foreground" href={COMPARE_DATA_URL}>
            Edit the data
          </a>{' '}
          with a link to the source.
        </p>
        <dl className="mt-3 grid gap-x-8 gap-y-3 sm:grid-cols-2">
          {frameworks.map((fw) => (
            <div key={fw.id}>
              <dt className="font-medium text-fd-foreground">
                {fw.name} <span className="font-normal">· {fw.version}</span>
              </dt>
              <dd className="mt-1 flex flex-wrap gap-x-3 gap-y-1">
                {fw.sources.map((s) => (
                  <a key={s.url} href={s.url} className="underline decoration-fd-border underline-offset-2 hover:text-fd-foreground">
                    {s.label}
                  </a>
                ))}
              </dd>
            </div>
          ))}
        </dl>
      </details>
    </div>
  );
}

function FrameworkHeader({ fw }: { fw: Framework }) {
  return (
    <th
      scope="col"
      className={cn(
        'relative w-44 min-w-44 border-b px-4 py-4 align-bottom font-normal',
        fw.highlight && 'bg-fd-primary/[0.06]',
      )}
    >
      {fw.highlight && <span aria-hidden className="bg-flow absolute inset-x-0 top-0 h-0.5" />}
      <span className={cn('block font-semibold tracking-tight', fw.highlight ? 'text-flow' : 'text-fd-foreground')}>
        {fw.name}
      </span>
      <span className="mt-0.5 block text-xs text-fd-muted-foreground">{fw.kind}</span>
    </th>
  );
}

function TextRow({ label, values }: { label: string; values: string[] }) {
  return (
    <tr>
      <th scope="row" className="sticky left-0 z-10 border-r border-b bg-fd-card px-4 py-3 align-top font-medium">
        {label}
      </th>
      {values.map((v, i) => (
        <td
          key={frameworks[i].id}
          className={cn(
            'border-b px-4 py-3 align-top text-xs leading-snug text-fd-muted-foreground',
            frameworks[i].highlight && 'bg-fd-primary/[0.06] text-fd-foreground',
          )}
        >
          {v}
        </td>
      ))}
    </tr>
  );
}

const SUPPORT_LABEL: Record<Support, string> = {
  yes: 'Yes',
  partial: 'Partial',
  no: 'No',
  unverified: 'Not verified',
};

function MatrixCell({ cell, highlight }: { cell: Cell; highlight?: boolean }) {
  return (
    <td className={cn('border-b px-4 py-3 align-top', highlight && 'bg-fd-primary/[0.06]')}>
      <span className="flex items-start gap-2">
        <Mark value={cell.value} />
        <span className="min-w-0">
          <span className="sr-only">{SUPPORT_LABEL[cell.value]}. </span>
          {cell.note ? (
            <span className="block text-xs leading-snug text-fd-muted-foreground">{cell.note}</span>
          ) : (
            <span aria-hidden className="block text-xs leading-snug text-fd-muted-foreground">
              {SUPPORT_LABEL[cell.value]}
            </span>
          )}
        </span>
      </span>
    </td>
  );
}

function Mark({ value, className }: { value: Support; className?: string }) {
  const base = cn('mt-px size-4 shrink-0', className);
  switch (value) {
    case 'yes':
      return (
        <svg aria-hidden viewBox="0 0 16 16" className={cn(base, 'text-emerald-600 dark:text-emerald-400')}>
          <circle cx="8" cy="8" r="7.25" fill="currentColor" opacity="0.14" />
          <path d="m5 8.2 2 2 4-4.4" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      );
    case 'partial':
      return (
        <svg aria-hidden viewBox="0 0 16 16" className={cn(base, 'text-amber-600 dark:text-amber-400')}>
          <circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" strokeWidth="1.5" />
          <path d="M8 1.5a6.5 6.5 0 0 1 0 13Z" fill="currentColor" />
        </svg>
      );
    case 'no':
      return (
        <svg aria-hidden viewBox="0 0 16 16" className={cn(base, 'text-fd-muted-foreground/70')}>
          <path d="M4.5 8h7" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
        </svg>
      );
    default:
      return (
        <svg aria-hidden viewBox="0 0 16 16" className={cn(base, 'text-fd-muted-foreground/70')}>
          <circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" strokeWidth="1.2" strokeDasharray="2 2" />
        </svg>
      );
  }
}

function Legend() {
  return (
    <ul className="flex flex-wrap items-center gap-x-4 gap-y-1">
      {(['yes', 'partial', 'no'] as const).map((v) => (
        <li key={v} className="inline-flex items-center gap-1.5">
          <Mark value={v} className="mt-0" />
          {SUPPORT_LABEL[v]}
        </li>
      ))}
    </ul>
  );
}
