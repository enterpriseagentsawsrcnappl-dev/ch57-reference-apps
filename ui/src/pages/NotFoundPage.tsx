import { Link } from 'react-router-dom';
import { PageHeader } from '../components/ui';

export function NotFoundPage() {
  return (
    <>
      <PageHeader title="Page not found" subtitle="This route is not part of the catalogue UI." />
      <Link className="btn" to="/">Back to the overview</Link>
    </>
  );
}
