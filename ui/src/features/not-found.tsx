import { SearchX } from 'lucide-react';
import { Link } from 'react-router';
import { Page, PageHeader } from '@/components/console/page';
import { EmptyState } from '@/components/console/states';
import { Button } from '@/components/ui/button';
import { useCrumbs } from '@/app/breadcrumbs';

export function NotFoundPage() {
  useCrumbs([{ label: 'Not found' }]);
  return (
    <Page>
      <PageHeader title="Not found" subtitle="This address isn't a console screen." />
      <EmptyState
        icon={SearchX}
        action={
          <Button asChild>
            <Link to="/">Go to Overview</Link>
          </Button>
        }
      >
        Nothing lives at this address.
      </EmptyState>
    </Page>
  );
}
