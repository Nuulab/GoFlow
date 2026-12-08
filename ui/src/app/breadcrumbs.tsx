// The location path: pages declare their crumbs; the top bar
// renders them and the document title follows the last one.
import * as React from 'react';

export interface Crumb {
  label: string;
  to?: string;
  mono?: boolean;
}

interface Ctx {
  crumbs: Crumb[];
  setCrumbs: (c: Crumb[]) => void;
}

const CrumbsContext = React.createContext<Ctx>({ crumbs: [], setCrumbs: () => {} });

export function CrumbsProvider({ children }: { children: React.ReactNode }) {
  const [crumbs, setCrumbs] = React.useState<Crumb[]>([]);
  const value = React.useMemo(() => ({ crumbs, setCrumbs }), [crumbs]);
  return <CrumbsContext.Provider value={value}>{children}</CrumbsContext.Provider>;
}

export function useCrumbsValue(): Crumb[] {
  return React.useContext(CrumbsContext).crumbs;
}

/** Declares the page's location path. Pass a stable value (or memoise it). */
export function useCrumbs(crumbs: Crumb[] | null) {
  const { setCrumbs } = React.useContext(CrumbsContext);
  const key = crumbs ? JSON.stringify(crumbs) : null;
  React.useEffect(() => {
    if (key) setCrumbs(JSON.parse(key) as Crumb[]);
  }, [key, setCrumbs]);
}

export function useDocumentTitle(title: string) {
  React.useEffect(() => {
    document.title = title ? `${title} · GoFlow Console` : 'GoFlow Console';
  }, [title]);
}
