import { useCallback, useContext, useRef, useState } from 'react';
import type { UseQueryResult } from '@tanstack/react-query';
import { CLIBackend, useT } from '../../i18n';
import { Options } from '../../ui/controls';
import { Icon } from '../../ui/icon';
import { ComposerPopover } from '../session/composer-popover';
import type { useComposerPopovers } from '../session/composer-row';

export type Project = { cwd: string; name: string; ambiguous?: boolean };
export type StartOptions = {
  projects: Project[];
  branches: string[];
  baseBranch: string | null;
  currentBranch: string | null;
  scratchAvailable: boolean;
};

const SCRATCH = '';
const IN_PLACE = '';

export function ProjectPicker({ popover, folders, cwd, branch, options, scratchAvailable, discoveryPending, busy, onProject, onBranch }: {
  popover: ReturnType<ReturnType<typeof useComposerPopovers>['popover']>;
  folders: Project[];
  cwd: string;
  branch: string;
  options: UseQueryResult<StartOptions>;
  scratchAvailable: boolean;
  discoveryPending: boolean;
  busy: boolean;
  onProject: (cwd: string) => void;
  onBranch: (branch: string) => void;
}) {
  const t = useT();
  const cli = useContext(CLIBackend);
  const filterField = useRef<HTMLInputElement>(null);
  const [details, setDetails] = useState(false), [filter, setFilter] = useState('');
  const selected = folders.find(f => f.cwd === cwd);
  const current = options.data?.currentBranch;
  const branchLabel = branch || current;
  const name = selected?.name ?? cwd;
  const label = cwd ? (branchLabel ? `${name} · ${branchLabel}` : name)
    : t(scratchAvailable ? 'start.scratch' : discoveryPending ? 'start.projectsLoading' : 'start.pickProject');
  const query = filter.trim().toLowerCase();
  const projects = folders.filter(f => !query || f.name.toLowerCase().includes(query) || f.cwd.toLowerCase().includes(query));
  const path = filter.trim();
  const usePath = cli && (path.startsWith('/') || path.startsWith('~/'));
  const projectOptions = [
    ...(usePath ? [{ id: path, name: t('start.usePath', { path }) }] : []),
    ...(scratchAvailable && !usePath ? [{ id: SCRATCH, name: t('start.scratch') }] : []),
    ...projects.filter(f => !usePath || f.cwd !== path).map(f => ({ id: f.cwd, name: f.name, description: f.ambiguous ? f.cwd : undefined })),
  ];
  const focusBranch = useCallback((section: HTMLElement | null) => {
    section?.querySelector<HTMLButtonElement>('button[role=radio][aria-checked=true]')?.focus({ preventScroll: true });
  }, []);
  const showProjects = () => { setDetails(false); setFilter(''); };
  const close = () => { popover.onChange(null); showProjects(); };
  const select = (next: string) => {
    onProject(next);
    if (next) setDetails(true);
    else close();
  };
  const branchOptions = [
    { id: IN_PLACE, name: t(current ? 'start.currentBranch' : 'start.inPlace', { branch: current ?? '' }) },
    ...(options.data?.branches ?? []).map(id => ({ id, name: t('start.worktreeFrom', { branch: id }) })),
  ];

  return (
    <ComposerPopover {...popover} initialFocus={filterField} label={t('filter.project')} onChange={state => { showProjects(); popover.onChange(state); }}
      trigger={<button type="button" className="composer-chip start-project-chip" disabled={busy}
        title={label} aria-label={t('compose.setting', { setting: t('filter.project'), value: label })}>
        <Icon name="box" /><span className="one">{label}</span><Icon name="dn" small />
      </button>}>
      {details && cwd ? <section className="start-project-options" ref={focusBranch}>
        <button type="button" className="start-project-back" onClick={showProjects}><Icon name="back" />{t('start.allProjects')}</button>
        <h3 className="one" title={name}>{name}</h3>
        {options.isPending && <p className="hint" role="status">{t('start.branchesLoading')}</p>}
        {options.isError && <p className="hint" role="status">{t('start.branchesUnavailable')}</p>}
        <Options list label={t('start.branch')} value={branch} options={branchOptions} disabled={busy}
          onPick={next => { onBranch(next); close(); }} />
      </section> : <section className="start-project-options">
        <h3>{t('filter.project')}</h3>
        {(cli || folders.length > 8) && <input ref={filterField} className="tf" type="search" value={filter} onChange={e => setFilter(e.target.value)}
          onKeyDown={e => {
            if (e.key !== 'Enter' || e.nativeEvent.isComposing || !usePath) return;
            e.preventDefault();
            if (!busy) select(path);
          }}
          aria-label={t('start.filterProjects')} placeholder={t('start.filterProjects')} />}
        {discoveryPending && <p className="hint" role="status">{t('start.projectsLoading')}</p>}
        {!discoveryPending && !projects.length && !usePath && <p className="hint">{t(query ? 'start.noMatchingProjects' : 'new.noFolders')}</p>}
        <Options list label={t('filter.project')} value={usePath ? path : cwd || (scratchAvailable ? SCRATCH : null)}
          options={projectOptions} disabled={busy} onPick={select} />
      </section>}
    </ComposerPopover>
  );
}
