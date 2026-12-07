import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { runJob } from '../../api/jobs';
import { useSessions } from '../../api/sessions';
import { useT } from '../../i18n';
import { useAct } from '../../ui/act';
import { useArmed } from '../../ui/armed';
import { Button } from '../../ui/button';
import './blocker.css';

/** Icon fonts draw buttons with private characters; read as text they are only boxes. */
const plain = (text: string): string => text.replace(/[\uE000-\uF8FF\u{F0000}-\u{FFFFD}\u{100000}-\u{10FFFD}]/gu, ' ').replace(/\s+/g, ' ').trim();
const desktopOnly = /\b(?:trust|sign[ -]?in|log[ -]?in|authenticat\w*|password|passcode|credentials?|verification code|enter your|fill (?:in|out)|pairing code|submit)\b|信任|登录|登入|验证|密码|凭据|填写|配对码|提交/i;
const destructive = /\b(?:delete|erase|reset|discard|remove permanently)\b|删除|清除|重置|永久移除/i;
type Press = { key: string; hash: string; label: string; index: number };

/** The fallback send was stopped by a dialog. Show its snapshot, if the computer has one. */
export function Blocker({ onClosed }: { onClosed: () => void }) {
  const t = useT(), q = useQueryClient(), dialog = useSessions().data?.blocker;
  const { busy, run } = useAct(), [hidden, setHidden] = useState('');
  const [pending, setPending] = useState<Press>();
  useEffect(() => { void q.invalidateQueries({ queryKey: ['sessions'], exact: true }); }, [q]);
  const key = dialog?.text?.slice(0, 80) ?? '';
  // Keep the positions the server uses and the original label it checks.
  const names = (dialog?.buttons ?? []).filter(n => /[A-Za-z0-9]/.test(n));
  const text = plain(dialog?.text ?? '').slice(0, 300);
  const hash = dialog?.hash ?? '';
  const onComputer = !hash || desktopOnly.test([text, ...names].join(' '));
  const identity = hash || key;
  const show = !!key && hidden !== identity;
  const confirm = pending?.key === key && pending.hash === hash && names[pending.index] === pending.label ? pending : undefined;
  const ready = useArmed(confirm ? JSON.stringify(confirm) : '');
  const press = (action: Press) => void run(async () => {
    setPending(undefined);
    const result = await runJob<{ closed?: boolean }>('/api/dialog/press', action);
    if (result.closed) {
      setHidden(action.hash);
      onClosed();
    }
    void q.invalidateQueries({ queryKey: ['sessions'], exact: true });
  }, () => { void q.invalidateQueries({ queryKey: ['sessions'], exact: true }); });

  if (key && !show) return null;   // put away by the person
  return (
    <section className="bl" role="alert" aria-label={t('notify.dialog')}>
      <b>{t('notify.dialog')}</b>
      {show && text && !onComputer && <p>{text}</p>}
      {show && !onComputer ? (
        <>
          <div className="o2">
            {names.map((name, index) => <Button key={index} small busy={busy} disabled={!!confirm} onClick={() => {
              const action = { key, hash, label: name, index };
              if (destructive.test(name)) setPending(action);
              else press(action);
            }}>{plain(name) || name}</Button>)}
            <Button small busy={busy} disabled={!!confirm} onClick={() => press({ key, hash, label: 'Dismiss', index: -1 })}>{t('notify.dialogClose')}</Button>
          </div>
          {confirm ? <>
            <p>{t('notify.dialogIrreversible')}</p>
            <div className="o2">
              <Button small onClick={() => setPending(undefined)}>{t('ui.cancel')}</Button>
              <Button small kind="danger" disabled={!ready} onClick={() => press(confirm)}>{t('notify.dialogConfirm', { label: plain(confirm.label) })}</Button>
            </div>
          </> : <button type="button" className="lk" disabled={busy} onClick={() => setHidden(hash)}>{t('notify.dialogHide')}</button>}
        </>
      ) : <p>{t('notify.dialogComputer')}</p>}
    </section>
  );
}
