import { CircleCheckBig } from 'lucide-react';
import * as React from 'react';
import { useSearchParams } from 'react-router';
import { useCrumbs } from '@/app/breadcrumbs';
import { Page, PageBody, PageHeader } from '@/components/console/page';
import { EmptyState, QueryState } from '@/components/console/states';
import { Segmented } from '@/components/ui/toggle-group';
import { useApprovals, useMissions } from '@/data/factory';
import { humanize } from '@/status/status-map';
import type { Approval } from '@/types/api';
import { ApprovalCard, approvalSubject, DecisionDialog } from './approvals';
import { factoryUnavailable, useProjectMap } from './common';

export function ApprovalsPage() {
  useCrumbs([{ label: 'Factory' }, { label: 'Approvals' }]);
  const [params, setParams] = useSearchParams();
  const tab = params.get('tab') === 'decided' ? 'decided' : 'pending';
  const pending = useApprovals('pending');
  const all = useApprovals();
  const missions = useMissions();
  const pmap = useProjectMap();
  const mmap = React.useMemo(() => new Map((missions.data ?? []).map((m) => [m.id, m])), [missions.data]);
  const [deciding, setDeciding] = React.useState<{ a: Approval; d: 'approve' | 'reject' } | null>(null);
  const query = tab === 'pending' ? pending : all;
  return (
    <Page>
      <PageHeader
        title="Approvals"
        subtitle="Decisions waiting on a person. A pending approval stops its mission until decided."
        toolbar={
          <Segmented
            label="Approvals view"
            value={tab}
            onValueChange={(v) => setParams(v === 'pending' ? {} : { tab: v }, { replace: true })}
            items={[
              { value: 'pending', label: 'Waiting', count: pending.data?.length },
              { value: 'decided', label: 'Decided' },
            ]}
          />
        }
      />
      <PageBody>
        <QueryState query={query} what="approvals" unavailable={factoryUnavailable}>
          {(list) => {
            const shown = tab === 'pending' ? list.filter((a) => a.status === 'pending') : list.filter((a) => a.status !== 'pending').sort((a, b) => Date.parse(b.decided_at ?? b.requested_at) - Date.parse(a.decided_at ?? a.requested_at));
            if (!shown.length) return <EmptyState icon={CircleCheckBig}>{tab === 'pending' ? 'Nothing waiting on you.' : 'No decisions yet.'}</EmptyState>;
            const groups = new Map<string, Approval[]>();
            for (const a of shown) groups.set(a.kind, [...(groups.get(a.kind) ?? []), a]);
            return (
              <div className="flex max-w-[960px] flex-col gap-6">
                {[...groups.entries()].map(([kind, items]) => (
                  <section key={kind} aria-label={`${humanize(kind)}, ${items.length}`} className="flex flex-col gap-2">
                    <h2 className="flex items-center gap-2 text-sm font-medium">
                      {humanize(kind)} <span className="text-xs text-muted-foreground tabular-nums">{items.length}</span>
                    </h2>
                    {items.map((a) => {
                      const m = mmap.get(a.mission_id);
                      return <ApprovalCard key={a.id} approval={a} mission={m} project={m ? pmap.get(m.project_id) : undefined} onDecide={(x, d) => setDeciding({ a: x, d })} />;
                    })}
                  </section>
                ))}
              </div>
            );
          }}
        </QueryState>
      </PageBody>
      <DecisionDialog approval={deciding?.a ?? null} decision={deciding?.d ?? 'approve'} onOpenChange={(o) => !o && setDeciding(null)} subject={deciding ? approvalSubject(deciding.a, mmap.get(deciding.a.mission_id)) : ''} />
    </Page>
  );
}
