import * as React from 'react';
import { Field } from '@/components/ui/label';
import { Textarea } from '@/components/ui/input';

/** Parses JSON on blur and on submit; an empty field is `{}` unless `allowEmpty` is false. */
export function parseJsonInput(text: string): { ok: true; value: unknown } | { ok: false; error: string } {
  if (!text.trim()) return { ok: true, value: {} };
  try {
    return { ok: true, value: JSON.parse(text) };
  } catch (e) {
    return { ok: false, error: `Enter valid JSON. ${(e as Error).message}` };
  }
}

export function JsonField({
  id,
  label,
  value,
  onChange,
  error,
  help,
  rows = 6,
  optional,
}: {
  id: string;
  label: string;
  value: string;
  onChange: (v: string) => void;
  error?: string | null;
  help?: React.ReactNode;
  rows?: number;
  optional?: boolean;
}) {
  return (
    <Field label={label} htmlFor={id} help={help} error={error} optional={optional}>
      <Textarea
        id={id}
        rows={rows}
        value={value}
        spellCheck={false}
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={error ? true : undefined}
        aria-describedby={`${id}-help`}
        className="font-mono text-xs"
        placeholder="{}"
      />
    </Field>
  );
}
