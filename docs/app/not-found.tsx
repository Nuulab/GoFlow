import Link from 'next/link';

export default function NotFound() {
  return (
    <main className="bg-grid relative flex flex-1 flex-col items-center justify-center gap-4 px-6 py-32 text-center">
      <p className="text-flow font-mono text-sm font-medium">404</p>
      <h1 className="text-3xl font-semibold tracking-tight">This page took a different route.</h1>
      <p className="max-w-md text-fd-muted-foreground">
        It may have moved during the docs refresh. Search the docs or start from the overview.
      </p>
      <div className="mt-2 flex gap-3">
        <Link href="/docs" className="rounded-full bg-fd-primary px-5 py-2 text-sm font-medium text-fd-primary-foreground">
          Open docs
        </Link>
        <Link href="/" className="rounded-full border px-5 py-2 text-sm font-medium hover:bg-fd-accent">
          Home
        </Link>
      </div>
    </main>
  );
}
