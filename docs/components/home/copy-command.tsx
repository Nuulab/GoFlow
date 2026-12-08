'use client';

import { useState } from 'react';
import { Check, Copy } from 'lucide-react';

export function CopyCommand({ command }: { command: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <button
      type="button"
      onClick={() =>
        void navigator.clipboard.writeText(command).then(() => {
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        })
      }
      className="group inline-flex max-w-full items-center gap-3 rounded-full border bg-fd-card/70 py-2 pr-2 pl-4 font-mono text-[13px] backdrop-blur transition hover:border-fd-primary/40"
      aria-label={`Copy: ${command}`}
    >
      <span className="text-fd-muted-foreground select-none">$</span>
      <span className="truncate">{command}</span>
      <span className="grid size-7 shrink-0 place-items-center rounded-full bg-fd-muted text-fd-muted-foreground transition group-hover:text-fd-foreground">
        {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
      </span>
    </button>
  );
}
