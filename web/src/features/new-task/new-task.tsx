import { createContext, useCallback, useContext, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { create } from 'zustand';
import { useSearchParams } from 'react-router';
import { call } from '../../api/http';
import { useModels } from '../../api/models';
import { useFolders } from '../../api/sessions';
import { drafts } from '../../domain/drafts';
import { EFFORTS, forClaude, fromClaude, type Effort } from '../../domain/effort';
import { modelLabel } from '../../domain/format';
import { local } from '../../domain/local';
import { starting } from '../../domain/panel';
import { outbox } from '../../api/outgoing';
import { useT, type Key } from '../../i18n';
import { useBoot } from '../../shell';
import { useAct } from '../../ui/act';
import { useGo } from '../../ui/go';
import { PageHead } from '../../ui/page';
import { useWide } from '../../ui/wide';
import { AttachmentChips } from '../attach/attachments';
import { isPicture } from '../attach/upload';
import { useAttachments, useFileDrop } from '../attach/use-attachments';
import { describePermissionMode, type PickableMode } from '../commands/permission-mode';
import { useFastMode } from '../controls/session-model';
import { ComposerMeasure, useComposerBox } from '../session/composer';
import { ComposerControls, useComposerPopovers } from '../session/composer-row';
import { useCell } from '../split/cell';
import { ProjectPicker, type Project, type StartOptions } from './project-picker';
import './new-task.css';

type Choices = { model?: string; effort?: Effort; mode?: PickableMode };
type Last = Choices & { cwd?: string; folders?: Record<string, Choices>; scratch?: Choices };
const LEVELS = EFFORTS.filter(e => e !== 'ultracode');
const optionsPath = '/api/ext/start/options';
const projectOptionsKey = (cwd: string) => ['start-options', cwd];
const startProblems: Record<string, Key> = {
  CDP_UNAVAILABLE: 'start.desktopUnavailable',
  BAD_CWD: 'start.folderMissing',
  BAD_MODEL: 'start.modelUnavailable',
  PROMPT_TOO_LONG: 'start.promptLimit',
  BAD_START_OPTIONS: 'start.badOptions',
  START_FAILED: 'start.refused',
  START_TRUST_REQUIRED: 'start.trust',
  INVALID_ATTACHMENT: 'start.attachmentGone',
  SCRATCH_UNAVAILABLE: 'start.scratchUnsupported',
  SCRATCH_DISABLED_BY_POLICY: 'start.scratchPolicy',
  SCRATCH_SETTINGS_UNREADABLE: 'start.scratchSettings',
  SCRATCH_FAILED: 'start.scratchFailed',
};

export const NewTaskGeneration = createContext<number | null>(null);
const startsInFlight = create<ReadonlySet<number | string>>(() => new Set());

function trackStart(key: number | string, active: boolean): void {
  startsInFlight.setState(previous => {
    const keys = new Set(previous);
    if (active) keys.add(key);
    else keys.delete(key);
    return keys;
  }, true);
}

function combineProjects(recent: Project[], detected: Project[]): Project[] {
  const folders = new Map(recent.map(f => [f.cwd, f]));
  for (const f of detected) if (!folders.has(f.cwd)) folders.set(f.cwd, f);
  const counts = new Map<string, number>();
  for (const f of folders.values()) counts.set(f.name, (counts.get(f.name) ?? 0) + 1);
  return Array.from(folders.values(), f => ({ ...f, ambiguous: (counts.get(f.name) ?? 0) > 1 }));
}

function recentProjects(folders: Project[], limit: number, initialProject?: string): Project[] {
  const first = folders.slice(0, limit);
  const linked = folders.find(folder => folder.cwd === initialProject);
  // Keep a project opened from the sidebar visible even if it falls below the cutoff.
  return linked && !first.includes(linked) ? [...first.slice(0, limit - 1), linked] : first;
}

export function NewTask() {
  const go = useGo(), t = useT(), project = useSearchParams()[0].get('project') ?? undefined;
  return <main id="main">
    <PageHead title={t('start.sessionTitle')} />
    <NewTaskForm key={project ?? ''} draftKey="new" project={project} onStarted={id => go.to(`/s/${encodeURIComponent(id)}`, { replace: true })} />
  </main>;
}

/** `project`: the folder to start in (from a project's + in the list); without it, scratch. */
export function NewTaskForm({ draftKey, onStarted, project }: { draftKey: string; onStarted: (id: string) => void; project?: string }) {
  const t = useT(), wide = useWide(), q = useQueryClient(), boot = useBoot().data, { labels } = useModels();
  const cell = useCell(), focused = cell?.focused ?? true;
  const [compactCell, setCompactCell] = useState(true);
  const measureLayout = useCallback((element: HTMLDivElement | null) => {
    if (!element || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(([entry]) => {
      if (!entry) return;
      const { width, height } = entry.contentRect;
      setCompactCell(width < 600 || height < 315);
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  const compact = !wide || (!!cell && compactCell);
  const recentLabel = useId();
  const { busy: acting, run } = useAct();
  const last = useMemo(() => local.get<Last>('ccdr.new', {}), []);
  const startKey = useContext(NewTaskGeneration) ?? draftKey;
  const startingHere = startsInFlight(keys => keys.has(startKey));
  const busy = acting || startingHere;
  const fastMode = useFastMode();
  const recent = useFolders(true);
  const detected = useQuery({ queryKey: ['start-options'], staleTime: 60000, queryFn: ({ signal }) => call<StartOptions>(optionsPath, { signal }) });
  const folders = useMemo(() => combineProjects(recent.data?.folders ?? [], detected.data?.projects ?? []), [recent.data, detected.data]);
  const scratchAvailable = detected.data?.scratchAvailable === true;
  const [text, setText] = useState(() => drafts.get(draftKey));
  const [cwd, setCwd] = useState(project ?? ''), [branch, setBranch] = useState('');
  const [overrides, setOverrides] = useState<Choices>({}), [problem, setProblem] = useState<Key>();
  const form = useRef<HTMLFormElement>(null), input = useRef<HTMLTextAreaElement>(null), measure = useRef<HTMLTextAreaElement>(null);
  const projectRow = useRef<HTMLDivElement>(null), dock = useRef<HTMLDivElement>(null), popovers = useComposerPopovers(form);
  const attach = useAttachments(`start:${draftKey}`), files = attach.files.length > 0;
  useFileDrop(() => dock.current, attach.add, busy || attach.busy);
  useComposerBox(input, measure, text, focused, !busy);
  useLayoutEffect(() => drafts.subscribe(draftKey, setText), [draftKey]);

  const saved = cwd ? last.folders?.[cwd] ?? (last.cwd === cwd ? last : {}) : last.scratch;
  const pick = { ...saved, ...overrides };
  const change = (choice: Choices) => setOverrides(previous => ({ ...previous, ...choice }));
  const model = pick.model ?? modelLabel(boot?.startDefaults?.model ?? null, labels);
  const wanted = pick.effort ?? fromClaude(boot?.startDefaults?.effort);
  const effort = wanted === 'ultracode' ? 'medium' : wanted;
  const mode = describePermissionMode(pick.mode, t).selected ?? 'bypassPermissions';

  const options = useQuery({
    queryKey: projectOptionsKey(cwd), enabled: !!cwd, staleTime: 60000,
    queryFn: ({ signal }) => call<StartOptions>(`${optionsPath}?${new URLSearchParams({ cwd })}`, { signal }),
  });
  const validBranch = !branch || options.data?.branches?.includes(branch);
  const tooLong = text.length > 24000;
  const ready = !busy && !attach.busy && (!!text.trim() || files) && (!files || attach.online) && (!!cwd || scratchAvailable) && !tooLong && !!validBranch;
  const start = () => {
    if (!ready || startsInFlight.getState().has(startKey)) return;
    void run(() => attach.send(async paths => {
      setProblem(undefined);
      const body = {
        ...(cwd ? { cwd } : { scratch: true }), prompt: text.trim(), ...(paths.length ? { attachments: paths } : {}),
        ...(model ? { model } : {}), effort: forClaude(effort), mode,
        worktree: !!branch, ...(branch ? { branch } : {}),
      };
      trackStart(startKey, true);
      try {
        // A split cell can unmount behind a cover page while its request is running.
        const r = await call<{ sessionId: string; indexed?: boolean }>('/api/ext/start', { body, timeoutMs: 40000 });
        const previous = local.get<Last>('ccdr.new', {});
        const choices = { model, effort, mode };
        if (cwd) {
          const saved = previous.cwd ? { [previous.cwd]: { model: previous.model, effort: previous.effort }, ...previous.folders } : previous.folders;
          local.set('ccdr.new', { ...previous, cwd, model, effort, folders: { ...saved, [cwd]: choices } } satisfies Last);
        } else {
          local.set('ccdr.new', { ...previous, scratch: choices } satisfies Last);
        }
        if (draftKey === 'new') drafts.clear(draftKey);
        if (r.indexed === false) starting.set(r.sessionId, Date.now() + 20000);
        // Claude has the prompt: show it in the new session at once, until the conversation does.
        outbox.addDelivered(r.sessionId, text.trim(), paths);
        void q.invalidateQueries({ queryKey: ['sessions'] });
        onStarted(r.sessionId);
      } finally {
        trackStart(startKey, false);
      }
    }), f => {
      if (f.code && Object.hasOwn(startProblems, f.code)) {
        setProblem(startProblems[f.code]);
        if (f.code === 'SCRATCH_UNAVAILABLE') void q.invalidateQueries({ queryKey: ['start-options'] });
        return true;
      }
      if (!['offline', 'timeout', 'server'].includes(f.kind)) return false;
      setProblem('new.unsure');
      return true;
    });
  };
  const chooseProject = (next: string) => {
    setBranch('');
    setCwd(next);
    setProblem(undefined);
  };
  const projectPopover = { ...popovers.popover('project'), anchor: wide ? undefined : projectRow };
  const picker = <ProjectPicker popover={projectPopover} {...{ folders, cwd, branch, options, scratchAvailable, busy }}
    discoveryPending={detected.isPending || recent.isPending}
    onProject={next => { if (cwd !== next) chooseProject(next); else setProblem(undefined); }}
    onBranch={next => { setBranch(next); setProblem(undefined); }} />;
  const name = folders.find(folder => folder.cwd === cwd)?.name ?? cwd;
  const current = options.data?.currentBranch;
  const where = cwd
    ? branch ? t('start.whereWorktree', { name, branch })
      : current ? t('start.whereCurrentBranch', { name, branch: current }) : t('start.whereProject', { name })
    : scratchAvailable ? t('start.whereScratch')
      : t(detected.isPending ? 'start.projectsLoading' : boot?.backend === 'cli' ? 'start.pickProject' : 'start.scratchUnavailable');
  const suggestions = recentProjects(folders, compact ? 3 : 4, project);
  const recents = suggestions.length > 0 && <div className="start-recents" role="group" aria-labelledby={recentLabel}>
    <span className="start-recents-label" id={recentLabel}>{t('start.recentProjects')}</span>
    <div className="start-recent-chips">
      {suggestions.map(folder => {
        const selected = folder.cwd === cwd;
        const knownBranch = q.getQueryData<StartOptions>(projectOptionsKey(folder.cwd))?.currentBranch;
        return <button key={folder.cwd} type="button" className="start-recent-chip" aria-pressed={selected} disabled={busy}
          title={folder.ambiguous ? folder.cwd : undefined} onClick={() => chooseProject(selected ? '' : folder.cwd)}>
          <span className="one">{folder.name}</span>
          {knownBranch && <>{' '}<small className="one">{knownBranch}</small></>}
        </button>;
      })}
    </div>
  </div>;

  return <div className="start-page" data-compact={compact || undefined} ref={cell ? measureLayout : undefined}>
    <div className="start-intro">
      <h2>{t('start.heading')}</h2>
      <p aria-live="polite">{where}</p>
      {compact && recents}
    </div>
    <div className="start-stack">
      {compact && <div className="start-project-row" ref={projectRow}>{picker}</div>}
      <div className="dk start-dock" ref={dock}>
        <form className="in" ref={form} onSubmit={e => { e.preventDefault(); start(); }}>
          <AttachmentChips {...attach} />
          <textarea ref={input} rows={1} value={text} onChange={e => drafts.set(draftKey, e.target.value)} onKeyDown={e => {
            if (e.nativeEvent.isComposing || e.keyCode === 229) return;
            const cmd = e.metaKey || e.ctrlKey;
            if (e.key === 'Enter' && (cmd || (wide && !e.shiftKey))) {
              e.preventDefault();
              e.stopPropagation();
              if (!cmd || focused) start();
            }
          }} onPaste={e => {
            const images = Array.from(e.clipboardData.files).filter(isPicture);
            if (images.length) { e.preventDefault(); attach.add(images); }
          }} disabled={busy} readOnly={attach.busy} aria-label={t('compose.label')} placeholder={t('start.firstMessage')} enterKeyHint={wide ? 'send' : 'enter'} />
          <ComposerMeasure measure={measure} />
          <ComposerControls canSend={ready} startBusy={busy || attach.busy} attach={{ add: attach.add, busy: busy || attach.busy }} project={compact ? undefined : picker} popovers={popovers}
            mode={{ ...describePermissionMode(mode, t), busy, error: null, change: next => { change({ mode: next }); popovers.popover('mode').onChange(null); }, clearError: () => {} }}
            settings={{
              model, effort, levels: LEVELS, pickModel: model => change({ model }), pickEffort: effort => change({ effort }),
              ...fastMode, modelBusy: busy, effortBusy: busy, fastDisabled: busy || fastMode.fastDisabled,
            }} />
          {busy && <p className="start-feedback hint" role="status">{t('new.starting')}</p>}
          {tooLong && <p className="start-feedback err">{t('new.tooLong')}</p>}
          {!validBranch && <p className="start-feedback err" role="alert">{t('start.branchGone')}</p>}
          {problem && <p className="start-feedback err" role="alert">{t(problem)}</p>}
        </form>
      </div>
    </div>
    {!compact && recents}
  </div>;
}
