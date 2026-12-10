import { useState } from 'react';
import { useT } from '../../i18n';
import type { FileDiff } from './api';

const LIMIT = 300;
type Row = { old?: number; next?: number; mark: string; text: string };

function parsePatch(patch: string): Row[] {
  const rows: Row[] = [];
  let old = 0, next = 0, inHunk = false;
  for (const line of patch.split(/\r?\n/)) {
    const header = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
    if (header) {
      old = Number(header[1]);
      next = Number(header[2]);
      inHunk = true;
      rows.push({ mark: '', text: line });
    } else if (inHunk) {
      const text = line.slice(1), mark = line[0];
      if (mark === '+') rows.push({ next: next++, mark, text });
      if (mark === '-') rows.push({ old: old++, mark, text });
      if (mark === ' ') rows.push({ old: old++, next: next++, mark, text });
      if (mark === '\\') rows.push({ mark: '', text: line });
    }
  }
  return rows;
}

function textRows(text: string | null, mark: '+' | '-'): Row[] {
  if (!text) return [];
  return text.replace(/\r?\n$/, '').split(/\r?\n/).map((line, i) =>
    ({ [mark === '+' ? 'next' : 'old']: i + 1, mark, text: line }));
}

export function Patch({ patch, binary, content, renamed, withheld }: Partial<FileDiff> & { renamed?: boolean; withheld?: boolean }) {
  const t = useT(), [all, setAll] = useState(false);
  const parsed = parsePatch(patch ?? '');
  const rows = parsed.length || binary || !content || content.oldText === content.newText ? parsed
    : [...textRows(content.oldText, '-'), ...textRows(content.newText, '+')];
  if (!rows.length) {
    const isBinary = binary || /^(?:Binary files .* differ|GIT binary patch)$/m.test(patch ?? '');
    const key = isBinary ? 'chg.binary' : withheld ? 'chg.withheld' : renamed && (patch || content?.oldText != null) ? 'chg.renameOnly'
      : patch ? 'chg.noText' : 'chg.noPatch';
    return <p className="hint">{t(key)}</p>;
  }
  return <div className="df" tabIndex={0} role="region" aria-label={t('chg.diff')}>
    <div className="dh">{(all ? rows : rows.slice(0, LIMIT)).map((row, i) => (
      <div key={i} className={row.mark === '+' ? 'dl add' : row.mark === '-' ? 'dl del' : 'dl'}>
        <i>{row.old}</i><i>{row.next}</i><b aria-hidden="true">{row.mark}</b><span>{row.text || ' '}</span>
      </div>
    ))}</div>
    {!all && rows.length > LIMIT && <button type="button" className="more" onClick={() => setAll(true)}>{t('chg.allLines', { n: rows.length })}</button>}
  </div>;
}
