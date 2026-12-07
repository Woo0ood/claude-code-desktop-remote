import { useEffect } from 'react';
import type { Cell } from '../../domain/split';
import { discardNew, newTaskDraftKey } from '../../domain/split-drafts';
import { useT } from '../../i18n';
import { Button } from '../../ui/button';
import { Sheet } from '../../ui/sheet';
import { NewTaskForm, NewTaskGeneration } from '../new-task/new-task';
import { resolveDiscardNew, startInCell } from './commands';

let lastGeneration = 0;
const generations = new WeakMap<Cell, number>();

function generationOf(cell: Cell): number {
  const existing = generations.get(cell);
  if (existing !== undefined) return existing;
  const generation = ++lastGeneration;
  generations.set(cell, generation);
  return generation;
}

export function NewTaskCell({ cell }: { cell: Extract<Cell, { kind: 'new' }> }) {
  const t = useT(), pending = discardNew(s => s.request?.cell === cell);
  const cancel = () => resolveDiscardNew(false);
  useEffect(() => () => {
    if (discardNew.getState().request?.cell === cell) resolveDiscardNew(false);
  }, [cell]);
  return <>
    <NewTaskGeneration.Provider value={generationOf(cell)}>
      <NewTaskForm draftKey={newTaskDraftKey(cell.key)} onStarted={id => startInCell(cell, id)} />
    </NewTaskGeneration.Provider>
    <Sheet open={pending} onClose={cancel} title={t('split.discardNew')}>
      <div className="ac">
        <Button onClick={cancel}>{t('ui.cancel')}</Button>
        <Button kind="danger" onClick={() => resolveDiscardNew(true)}>{t('split.discardNewConfirm')}</Button>
      </div>
    </Sheet>
  </>;
}
