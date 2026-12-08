'use client';

import { useEffect, useId, useState } from 'react';
import { useTheme } from 'next-themes';

const shared = { fontFamily: 'var(--font-geist-sans), ui-sans-serif, sans-serif', fontSize: '14px' };

// Palettes mirror the site tokens in app/global.css.
const DARK = {
  ...shared,
  darkMode: true,
  background: 'transparent',
  primaryColor: '#1a2133',
  primaryBorderColor: '#3d4c70',
  primaryTextColor: '#e7eaf3',
  secondaryColor: '#1d1a33',
  tertiaryColor: '#131a29',
  lineColor: '#7d8bab',
  textColor: '#c9cfdd',
  clusterBkg: '#121827',
  clusterBorder: '#2b3550',
  edgeLabelBackground: '#151b2a',
  actorBkg: '#1a2133',
  actorBorder: '#3d4c70',
  actorTextColor: '#e7eaf3',
  signalColor: '#9aa6c2',
  signalTextColor: '#e7eaf3',
  noteBkgColor: '#232a3f',
  noteTextColor: '#e7eaf3',
  noteBorderColor: '#3d4c70',
  activationBkgColor: '#26304a',
  sequenceNumberColor: '#0c0e16',
};

const LIGHT = {
  ...shared,
  background: 'transparent',
  primaryColor: '#f2f5fc',
  primaryBorderColor: '#b9c4dc',
  primaryTextColor: '#1c2333',
  secondaryColor: '#f5f2fc',
  tertiaryColor: '#fafbfe',
  lineColor: '#8590a8',
  textColor: '#2b3245',
  clusterBkg: '#f8f9fd',
  clusterBorder: '#dbe1ee',
  edgeLabelBackground: '#ffffff',
  actorBkg: '#f2f5fc',
  actorBorder: '#b9c4dc',
  signalColor: '#4a5470',
  noteBkgColor: '#fff8e6',
  noteBorderColor: '#ecd9a6',
};

/** Renders a Mermaid diagram that follows the site's light/dark theme. */
export function Mermaid({ chart }: { chart: string }) {
  const id = useId().replace(/[^a-zA-Z0-9]/g, '');
  const { resolvedTheme } = useTheme();
  const [svg, setSvg] = useState('');
  const [error, setError] = useState('');

  useEffect(() => {
    if (!resolvedTheme) return;
    let cancelled = false;
    void (async () => {
      try {
        const { default: mermaid } = await import('mermaid');
        mermaid.initialize({
          startOnLoad: false,
          securityLevel: 'strict',
          fontFamily: 'inherit',
          theme: 'base',
          themeVariables: resolvedTheme === 'dark' ? DARK : LIGHT,
        });
        const { svg } = await mermaid.render(`mermaid-${id}-${resolvedTheme}`, chart.trim());
        if (!cancelled) {
          setSvg(svg);
          setError('');
        }
      } catch (e) {
        if (!cancelled) setError(e instanceof Error ? e.message : 'Failed to render diagram');
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [chart, id, resolvedTheme]);

  if (error) {
    return (
      <pre className="my-6 overflow-x-auto rounded-xl border border-fd-error/40 bg-fd-error/5 p-4 text-xs text-fd-error">
        {error}
      </pre>
    );
  }

  return (
    <figure
      className="mermaid-host not-prose my-6 flex min-h-24 justify-center overflow-x-auto rounded-xl border bg-fd-card p-4"
      aria-busy={!svg}
      // Mermaid output is generated locally from trusted MDX content with securityLevel "strict".
      dangerouslySetInnerHTML={svg ? { __html: svg } : undefined}
    />
  );
}
