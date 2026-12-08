import { useQueryClient } from '@tanstack/react-query';
import { DropdownMenu } from 'radix-ui';
import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { asFailure } from '../../api/errors';
import { call } from '../../api/http';
import { reloadTranscript } from '../../api/transcript';
import { drafts } from '../../domain/drafts';
import { starting } from '../../domain/panel';
import { CLIBackend, useT, type Key } from '../../i18n';
import { Button, IconButton } from '../../ui/button';
import { useGo } from '../../ui/go';
import { Menu, MenuItem } from '../../ui/menu';
import { Sheet } from '../../ui/sheet';
import { toast } from '../../ui/toast';
import { useCell } from '../split/cell';
import './rewind.css';

type Target = { uuid: string } | { at: string };
type Eligibility = { uuid: string | null; can: boolean };
type Choice = { kind: 'rewind' | 'fork'; uuid: string };
type UndoChoice = { kind: 'undo'; before: string; prefill: string };

const History = createContext<{
  id: string; running: boolean; busy: boolean; choose: (choice: Choice) => void;
} | null>(null);

const reasons: Record<string, Key> = {
  REWIND_RUNNING: 'rewind.running',
  REWIND_BUSY: 'rewind.busy',
  REWIND_UNAVAILABLE: 'rewind.unavailable',
  UNDO_UNAVAILABLE: 'rewind.undoUnavailable',
  NO_SUCH_SESSION: 'rewind.missing',
  BAD_CWD: 'error.BAD_CWD',
};

function errorKey(error: unknown, action: Choice['kind'] | 'undo'): Key {
  const failure = asFailure(error);
  if (failure.kind === 'unpaired') return 'error.unpaired';
  if (failure.code && Object.hasOwn(reasons, failure.code)) return reasons[failure.code]!;
  if (action === 'fork') return 'rewind.forkFailed';
  return action === 'undo' ? 'rewind.undoFailed' : 'rewind.failed';
}

export function PromptHistory({ id, running, onRewind, children }: {
  id: string; running: boolean; onRewind: () => void; children: ReactNode;
}) {
  const t = useT(), q = useQueryClient(), go = useGo(), focused = useCell()?.focused ?? true;
  const cli = useContext(CLIBackend);
  const [choice, setChoice] = useState<Choice | UndoChoice | null>(null);
  const [busy, setBusy] = useState(false), [error, setError] = useState<Key | null>(null);
  const locked = useRef(false), mounted = useRef(false);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  useEffect(() => {
    if (!focused) {
      setChoice(null);
      setError(null);
    }
  }, [focused]);

  const undo = async (before: string, prefill: string) => {
    await call('/api/ext/rewind/undo', { body: { id } });
    if (drafts.get(id) === prefill) drafts.set(id, before);
    void reloadTranscript(q, id);
    toast.show({ text: t('rewind.undone') });
  };

  const confirm = async () => {
    if (!choice || locked.current || (running && (choice.kind !== 'fork' || cli))) return;
    locked.current = true;
    setBusy(true);
    setError(null);
    try {
      if (choice.kind === 'undo') {
        await undo(choice.before, choice.prefill);
      } else if (choice.kind === 'fork') {
        const { sessionId } = await call<{ sessionId: string }>('/api/ext/fork', { body: { id, uuid: choice.uuid } });
        starting.set(sessionId, Date.now() + 20_000);
        void q.invalidateQueries({ queryKey: ['sessions'] });
        if (mounted.current) go.to('/s/' + encodeURIComponent(sessionId));
      } else {
        const before = drafts.get(id);
        const { prefill, filesRestoredPartly } = await call<{ prefill: string; filesRestoredPartly?: boolean }>(
          '/api/ext/rewind', { body: { id, uuid: choice.uuid } });
        drafts.set(id, prefill);
        if (mounted.current) onRewind();
        void reloadTranscript(q, id);
        toast.show({
          text: t(cli && filesRestoredPartly ? 'rewind.filesRestoredPartly' : 'rewind.done'),
          action: {
            label: t('rewind.undo'),
            run: () => {
              if (cli) {
                if (mounted.current) {
                  setError(null);
                  setChoice({ kind: 'undo', before, prefill });
                }
              } else {
                void undo(before, prefill).catch(e => toast.show({ text: t(errorKey(e, 'undo')), tone: 'error' }));
              }
            },
          },
        });
      }
      setChoice(null);
    } catch (e) {
      setError(errorKey(e, choice.kind));
    } finally {
      locked.current = false;
      setBusy(false);
    }
  };

  const back = choice?.kind === 'rewind', undoing = choice?.kind === 'undo', blocked = (back || undoing || cli) && running;
  const title = t(undoing ? 'rewind.undoTitle' : back ? 'rewind.back' : 'rewind.fork');
  const close = () => { if (!locked.current) setChoice(null); };
  const choose = (next: Choice) => {
    if (!focused) return;
    setError(null);
    setChoice(next);
  };
  return (
    <History.Provider value={{ id, running, busy, choose }}>
      {children}
      {focused && <Sheet open={!!choice} onClose={close} title={title}>
        <div className="rewind-confirm">
          <p>{t(undoing ? 'rewind.confirmUndo' : back ? 'rewind.confirmBack' : 'rewind.confirmFork')}</p>
          {back && drafts.get(id) && <p className="hint">{t('rewind.replaceDraft')}</p>}
          {(error || blocked) && <p className="err" role="alert">{t(blocked ? 'rewind.running' : error!)}</p>}
          <div className="ac">
            <Button disabled={busy} onClick={close}>{t('ui.cancel')}</Button>
            <Button kind="primary" busy={busy} disabled={blocked} onClick={() => void confirm()}>
              {t(undoing ? 'rewind.undo' : back ? 'rewind.goBack' : 'rewind.makeFork')}
            </Button>
          </div>
        </div>
      </Sheet>}
    </History.Provider>
  );
}

export function PromptMenu({ target }: { target: Target }) {
  const history = useContext(History), t = useT();
  const cli = useContext(CLIBackend);
  const [result, setResult] = useState<Eligibility | 'error' | null>(null);
  const request = useRef<AbortController | null>(null);
  const close = () => request.current?.abort();
  useEffect(() => () => request.current?.abort(), []);
  if (!history) return null;
  const { id, running, busy, choose } = history;
  const label = t('rewind.menu');

  const open = () => {
    close();
    const controller = new AbortController();
    request.current = controller;
    setResult(null);
    const query = new URLSearchParams({ id, ...target });
    void call<Eligibility>('/api/ext/rewind/can?' + query, { signal: controller.signal }).then(
      result => { if (!controller.signal.aborted) setResult(result); },
      () => { if (!controller.signal.aborted) setResult('error'); },
    );
  };

  return (
    <Menu trigger={<IconButton icon="more" label={label} disabled={busy} />} label={label} onOpen={open} onClose={close}>
      {cli && running ? (
        <DropdownMenu.Item disabled className="mi rewind-menu-status" aria-live="polite">{t('rewind.running')}</DropdownMenu.Item>
      ) : result && result !== 'error' && result.uuid ? <>
        {result.can && !running && <MenuItem onPick={() => choose({ kind: 'rewind', uuid: result.uuid! })}>{t('rewind.back')}</MenuItem>}
        <MenuItem onPick={() => choose({ kind: 'fork', uuid: result.uuid! })}>{t('rewind.fork')}</MenuItem>
      </> : (
        <DropdownMenu.Item disabled className="mi rewind-menu-status" aria-live="polite">
          {t(result === 'error' ? 'rewind.checkFailed' : result ? 'rewind.noPoint' : 'rewind.checking')}
        </DropdownMenu.Item>
      )}
    </Menu>
  );
}
