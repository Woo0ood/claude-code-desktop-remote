import type { Block } from '../../domain/blocks';
import { useT } from '../../i18n';
import './log-cards.css';

/** A code review's findings, as the ReportFindings tool reports them: most severe first. */
export function FindingsCard({ b }: { b: Extract<Block, { k: 'findings' }> }) {
  const t = useT();
  return (
    <section className="nx fdg" aria-label={t('findings.title', { count: b.findings.length })}>
      <h2>{b.findings.length ? t('findings.title', { count: b.findings.length }) : t('findings.none')}</h2>
      {b.findings.length > 0 && <ol>{b.findings.map((f, i) => (
        <li key={i}>
          <div className="fdh">{f.severity && <span className={`sev ${f.severity}`}>{t(`findings.severity.${f.severity}` as never)}</span>}<span className="mono one">{f.file}{f.line ? `:${f.line}` : ''}</span></div>
          <p>{f.summary}</p>
          {f.scenario && <p className="dim">{f.scenario}</p>}
        </li>
      ))}</ol>}
    </section>
  );
}
