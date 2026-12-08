import { queryOptions } from '@tanstack/react-query';
import { call } from '../../api/http';

export type ChangedFile = {
  path: string;
  prev?: string;
  status: string;
  additions: number;
  deletions: number;
  conflicted?: boolean;
};
export type Summary = {
  repo: boolean;
  branch: string;
  base: string | null;
  totals: { files: number; additions: number; deletions: number; partial?: boolean };
  uncommitted: number | null;
  files: ChangedFile[];
  truncated: number;
};
export type Commit = { sha: string; shortSha: string; subject: string; date: number };
export type FileDiff = { patch: string | null; binary: boolean; content: { oldText: string | null; newText: string | null } | null };

const root = '/api/ext/changes';
export const changeKey = (id: string) => ['changes', id] as const;
function read<R>(id: string, part = '', params: Record<string, string> = {}) {
  return queryOptions({
    queryKey: [...changeKey(id), part, params],
    queryFn: ({ signal }) => call<R>(root + part + '?' + new URLSearchParams({ id, ...params }), { signal }),
    staleTime: 60000,
  });
}
export const repoQuery = (id: string) => read<{ repo: boolean }>(id, '', { probe: '1' });
export const summaryQuery = (id: string) => read<Summary>(id);
export const branchesQuery = (id: string) => read<{ branches: string[]; tips: Record<string, string> }>(id, '/branches');
export const commitsQuery = (id: string) => read<{ commits: Commit[] }>(id, '/commits');
export const commitQuery = (id: string, sha: string) =>
  read<{ files: (ChangedFile & { patch?: string })[]; patchesWithheld: boolean }>(id, '/commit', { sha });
export const fileQuery = (id: string, file: ChangedFile) =>
  read<FileDiff>(id, '/file', { path: file.path, ...(file.prev ? { prev: file.prev } : {}) });
export const switchBranch = (id: string, branch: string, tip: string) => call<{ branch: string }>(root + '/switch', { body: { id, branch, tip }, timeoutMs: 30000 });
