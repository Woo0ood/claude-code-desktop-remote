import { useContext, useId, useLayoutEffect, type ReactNode, type RefObject } from 'react';
import { create } from 'zustand';
import type { SlimSession } from '../../api/types';
import { effortName, effortShortName } from '../../domain/effort';
import { CLIBackend, useT } from '../../i18n';
import { Icon } from '../../ui/icon';
import { useWide } from '../../ui/wide';
import { AttachPicker } from '../attach/attachments';
import type { useAttachments } from '../attach/use-attachments';
import { PermissionModeOptions, usePermissionMode } from '../commands/permission-mode';
import { SessionModelOptions, useSessionModel } from '../controls/session-model';
import type { useStop } from '../controls/stop';
import { useCell } from '../split/cell';
import { ContextSection, PlanUsage, useContextUsage } from '../usage/usage';
import { ComposerPopover } from './composer-popover';
import './composer-row.css';

type Popover = { owner: string; name: 'mode' | 'context' | 'model' | 'project'; by: 'click' | 'hover' };
// The popovers are portaled, so hovering in another cell can replace the preview without focusing that cell.
const useOpenPopover = create<{ open: Popover | null }>(() => ({ open: null }));

function closePopover(owner: string, name?: Popover['name']) {
  const { open } = useOpenPopover.getState();
  if (open?.owner === owner && (!name || open.name === name)) useOpenPopover.setState({ open: null });
}

export function ComposerRow({ form, id, session, attach, tools, canSend, stop, showStop, running, compacting }: {
  form: RefObject<HTMLFormElement | null>;
  id: string;
  session: SlimSession | null;
  attach: Pick<ReturnType<typeof useAttachments>, 'add' | 'busy'>;
  tools?: ReactNode;
  canSend: boolean;
  stop?: ReturnType<typeof useStop>;
  showStop: boolean;
  /** The screen's view of a running session, which also knows a /compact the session list has not flagged yet. */
  running?: boolean;
  /** The screen has seen a /compact in flight, before the session list reports it as working. */
  compacting?: boolean;
}) {
  const mode = usePermissionMode(id, session?.permissionMode);
  const context = useContextUsage(id, !!session);
  const settings = useSessionModel(id, session);
  const popovers = useComposerPopovers(form);
  return <ComposerControls {...{ mode, context, settings, popovers, attach, tools, canSend, stop, showStop, running: running ?? !!session?.running, compacting }} />;
}

export function useComposerPopovers(form: RefObject<HTMLElement | null>) {
  const wide = useWide(), focused = useCell()?.focused ?? true;
  const owner = useId(), active = useOpenPopover(s => s.open), open = active?.owner === owner ? active : null;
  useLayoutEffect(() => () => closePopover(owner), [owner]);
  useLayoutEffect(() => { if (!focused) closePopover(owner); }, [focused, owner]);
  const popover = (name: Popover['name']) => ({
    state: open?.name === name ? open.by : null,
    anchor: wide ? undefined : form,
    onChange: (by: Popover['by'] | null) => {
      if (by) useOpenPopover.setState({ open: { owner, name, by } });
      else closePopover(owner, name);
    },
  });

  return { popover, active, closeAll: () => useOpenPopover.setState({ open: null }) };
}

type Settings = Parameters<typeof SessionModelOptions>[0];

export function ComposerControls({ mode, settings, context, popovers, attach, project, tools, canSend, stop, showStop, startBusy, running, compacting }: {
  mode: ReturnType<typeof usePermissionMode>;
  settings: Settings;
  context?: ReturnType<typeof useContextUsage>;
  popovers: ReturnType<typeof useComposerPopovers>;
  attach?: Pick<ReturnType<typeof useAttachments>, 'add' | 'busy'>;
  project?: ReactNode;
  tools?: ReactNode;
  canSend: boolean;
  stop?: ReturnType<typeof useStop>;
  showStop?: boolean;
  startBusy?: boolean;
  running?: boolean;
  compacting?: boolean;
}) {
  const t = useT(), wide = useWide();
  const cli = useContext(CLIBackend);
  const { popover, active, closeAll } = popovers;
  const modeName = mode.name ?? t('compose.modeUnknown');
  const chipMode = wide ? modeName : mode.shortName ?? modeName;
  const accessibleMode = startBusy !== undefined ? chipMode
    : modeName.includes(chipMode) ? modeName : t('compose.modeLabel', { full: modeName, short: chipMode });
  const contextName = t('usage.context');
  const contextLabel = context?.context
    ? t('compose.setting', { setting: contextName, value: context.percentUsed })
    : contextName;
  const model = settings.model || t('model.default');
  const chipModel = wide ? model : model.replace(/\s+\d.*$/, '');
  const effort = effortName(settings.effort, t);
  const effortShort = effortShortName(settings.effort, t);
  const modelLabel = `${chipModel} · ${effort}`;

  return (
    <div className="composer-row">
      {attach && <AttachPicker {...attach} onOpen={closeAll} />}
      <ComposerPopover {...popover('mode')} label={t('cmd.mode.title')}
        trigger={<button type="button" className="composer-chip composer-mode" data-warning={mode.danger || undefined} aria-busy={mode.busy || undefined}
          disabled={startBusy} title={modeName} aria-label={t('compose.setting', { setting: t('cmd.mode.title'), value: accessibleMode })}>
          <Icon name="shield" /><span className="one composer-mode-label">{chipMode}</span>{wide && <Icon name="dn" small />}
        </button>}>
        <PermissionModeOptions {...mode} />
      </ComposerPopover>
      {project}
      <span className="composer-space" />
      {context && (!cli || context.context) && <ComposerPopover {...popover('context')} label={contextName} hover={wide && active?.by !== 'click'}
        trigger={<button type="button" className="composer-ring" title={contextLabel} aria-label={contextLabel}>
          <svg viewBox="0 0 20 20" aria-hidden="true">
            <circle className="composer-ring-track" cx="10" cy="10" r="8" />
            {context.ratio > 0 && <circle cx="10" cy="10" r="8" pathLength="100" strokeDasharray={`${context.ratio * 100} 100`} transform="rotate(-90 10 10)" />}
          </svg>
        </button>}>
        <ContextSection {...context} running={running} compacting={compacting} />
        <PlanUsage summary />
      </ComposerPopover>}
      <ComposerPopover {...popover('model')} label={t('model.title')}
        trigger={<button type="button" className="composer-chip composer-model" disabled={startBusy} title={`${model} · ${effort}`}
          aria-busy={settings.modelBusy || settings.effortBusy || undefined}
          aria-label={t('compose.setting', { setting: t('model.title'), value: settings.fast?.on ? `${modelLabel} · ${t('fast.title')}` : modelLabel })}>
          <span className="one composer-model-label">{chipModel}</span>
          <span className="composer-effort-label">
            <span className="composer-effort-full">{` · ${effort}`}</span>
            <span className="composer-effort-short" aria-hidden="true">{` · ${effortShort}`}</span>
          </span>
          {settings.fast?.on && <Icon name="bolt" />}
        </button>}>
        <SessionModelOptions {...settings} />
      </ComposerPopover>
      {tools}
      {/* Keep the session's stop shortcut available while the visible slot is Send. */}
      {stop && !showStop && <button type="button" hidden data-key-for="stop" disabled={stop.busy} onClick={stop.stop} />}
      <button type={showStop ? 'button' : 'submit'} className="go" data-key-for={showStop ? 'stop' : startBusy !== undefined ? 'go' : undefined}
        aria-label={t(showStop ? 'stop.label' : 'compose.send')} aria-busy={(showStop ? stop?.busy : startBusy || attach?.busy) || undefined}
        title={startBusy ? t('new.starting') : showStop && stop?.busy ? t('stop.busy') : undefined} disabled={showStop ? stop?.busy : !canSend}
        onClick={showStop ? stop?.stop : undefined}>
        <Icon name="up" />
        <span className="stop-glyph" aria-hidden="true" />
      </button>
    </div>
  );
}
