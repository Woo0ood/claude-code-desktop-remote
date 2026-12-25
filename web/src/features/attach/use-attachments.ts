import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { newId } from '../../api/http';
import { MAX_UPLOAD, shrinkPhoto, upload, type UploadProblem } from './upload';

export type Attachment = { id: string; file: File; path?: string; percent?: number };
type Notice = { problem: UploadProblem; name: string };

// Keep file drafts when switching sessions in this tab, including any uploads that already finished.
const drafts = new Map<string, Attachment[]>();
export const hasAttachmentDrafts = () => drafts.size > 0;
const subscribe = (fn: () => void) => {
  window.addEventListener('online', fn);
  window.addEventListener('offline', fn);
  return () => {
    window.removeEventListener('online', fn);
    window.removeEventListener('offline', fn);
  };
};
const connected = () => navigator.onLine;

export function useAttachments(id: string) {
  const [files, setFiles] = useState(() => drafts.get(id) ?? []);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<Notice | null>(null);
  const online = useSyncExternalStore(subscribe, connected);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => {
    const ctl = active.current;
    if (!ctl) return;
    ctl.abort();
    active.current = null;
    const saved = drafts.get(id) ?? [];
    drafts.set(id, saved.map(a => ({ ...a, percent: undefined })));
  }, [id]);

  const save = useCallback((next: Attachment[]) => {
    if (next.length) drafts.set(id, next);
    else drafts.delete(id);
    setFiles(next);
  }, [id]);

  const add = useCallback((picked: File[]) => {
    if (!picked.length || active.current) return;
    const accepted = picked.filter(file => file.size <= MAX_UPLOAD);
    const tooBig = picked.filter(file => file.size > MAX_UPLOAD);
    save([...(drafts.get(id) ?? []), ...accepted.map(file => ({ id: newId(), file }))]);
    setNotice(tooBig.length ? { problem: 'size', name: tooBig.map(file => file.name).join(', ') } : null);
  }, [id, save]);

  const remove = (key: string) => {
    if (active.current) return;
    save((drafts.get(id) ?? []).filter(a => a.id !== key));
    setNotice(null);
  };

  /** `enqueue` may be async: the files stay until it finishes, so a failed start keeps them, already uploaded. */
  const send = async (enqueue: (paths: string[]) => void | Promise<void>) => {
    if (active.current) return;
    const list = drafts.get(id) ?? [];
    if (!list.length) return enqueue([]);
    if (!connected()) return;

    const ctl = new AbortController();
    active.current = ctl;
    setBusy(true);
    setNotice(null);
    const patch = (key: string, update: Partial<Attachment>) =>
      save((drafts.get(id) ?? []).map(a => a.id === key ? { ...a, ...update } : a));
    try {
      const paths: string[] = [];
      for (const a of list) {
        if (a.path) { paths.push(a.path); continue; }
        patch(a.id, { percent: 0 });
        const file = await shrinkPhoto(a.file);
        if (ctl.signal.aborted) return;
        const result = await upload(file, a.id, ctl.signal, percent => patch(a.id, { percent }));
        if (ctl.signal.aborted) return;
        if ('problem' in result) {
          patch(a.id, { percent: undefined });
          setNotice({ problem: result.problem, name: a.file.name });
          return;
        }
        paths.push(result.path);
        patch(a.id, { path: result.path, percent: undefined });
      }
      await enqueue(paths);
      save([]);
    } finally {
      if (active.current === ctl) {
        active.current = null;
        setBusy(false);
      }
    }
  };

  return { files, busy, notice, online, add, remove, send };
}

/** Files dropped anywhere on `target()` are attached; other drags pass through. */
export function useFileDrop(target: () => HTMLElement | null | undefined, add: (files: File[]) => void, busy: boolean) {
  useEffect(() => {
    const el = target();
    if (!el) return;
    const over = (e: DragEvent) => {
      if (!e.dataTransfer?.types.includes('Files')) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = busy ? 'none' : 'copy';
    };
    const drop = (e: DragEvent) => {
      if (!e.dataTransfer?.files.length) return;
      e.preventDefault();
      if (!busy) add(Array.from(e.dataTransfer.files));
    };
    el.addEventListener('dragover', over);
    el.addEventListener('drop', drop);
    return () => {
      el.removeEventListener('dragover', over);
      el.removeEventListener('drop', drop);
    };
  }, [add, busy]);
}
