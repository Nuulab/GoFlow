import { DocsLayout } from 'fumadocs-ui/layouts/notebook';
import { baseOptions, VersionBadge } from '@/lib/layout.shared';
import { source } from '@/lib/source';

export default function Layout({ children }: LayoutProps<'/docs'>) {
  const { nav, ...base } = baseOptions();
  return (
    <DocsLayout
      tree={source.getPageTree()}
      {...base}
      links={[{ type: 'custom', on: 'nav', children: <VersionBadge /> }]}
      tabMode="navbar"
      nav={{ ...nav, mode: 'top' }}
    >
      {children}
    </DocsLayout>
  );
}
