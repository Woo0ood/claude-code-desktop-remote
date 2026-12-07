import { useLocation, useSearchParams } from 'react-router';
import { useGo } from '../../ui/go';
import { Sheet } from '../../ui/sheet';
import { fileName } from '../side/file-reference';
import { FileView } from '../side/file-view';

/** A phone file sheet has an address so Back closes it. */
export function FileSheet({ id }: { id: string }) {
  const go = useGo(), here = useLocation().pathname, [q] = useSearchParams();
  const ref = q.get('file'), source = q.get('sent') === '1' ? 'sent' : 'work';
  return <Sheet open={!!ref} onClose={() => go.back(here)} title={ref ? fileName(ref) : ''} full wide>
    {ref && <FileView id={id} path={ref} source={source} artifact={source === 'work' && q.get('artifact') === '1'} sheet />}
  </Sheet>;
}
