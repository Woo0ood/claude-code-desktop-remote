import { useId } from 'react';
import type { Block } from '../../domain/blocks';
import { formatEaselValue, type EaselChart } from '../../domain/easel';
import { language } from '../../domain/prefs';
import { useT } from '../../i18n';

type Comparison = Extract<EaselChart, { form: 'bars' | 'share' }>;
type Timeline = Extract<EaselChart, { form: 'line' | 'columns' }>;
type Format = (value: number, label?: string) => string;

const color = (index: number) => `var(--easel-${index % 8})`;
const percent = (value: number) => `${Number((100 * value).toFixed(5))}%`;

function Legend({ items }: { items: { label: string; value?: string }[] }) {
  return <ul className="easel-legend">{items.map(({ label, value }, i) => (
    <li key={i}><i aria-hidden="true" style={{ backgroundColor: color(i) }} /><span>{label}</span>{value && <b>{value}</b>}</li>
  ))}</ul>;
}

function ComparisonPlot({ chart, format }: { chart: Comparison; format: Format }) {
  const t = useT(), locale = language(), { form } = chart;
  const rest = form === 'share' ? chart.rest : 0;
  const items = rest ? [...chart.items, { label: t('easel.other'), value: rest }] : chart.items;
  const scale = Math.max(Number.MIN_VALUE, ...items.map(item => Math.abs(item.value)));
  const values = items.map(item => item.value / scale);
  if (form === 'share') {
    const total = values.reduce((sum, value) => sum + value, 0);
    const share = new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: 1 });
    let offset = 0;
    return <>
      <svg className="easel-share" width="100%" height="20" aria-hidden="true">
        {items.map(({ label, value }, i) => {
          const ratio = values[i]! / total, x = offset;
          offset += ratio;
          return <rect key={i} x={percent(x)} width={percent(ratio)} height="20" fill={color(i)}><title>{label} · {format(value, label)}</title></rect>;
        })}
      </svg>
      <Legend items={items.map(({ label, value }, i) => ({
        label, value: share.format(values[i]! / total) + ' · ' + format(value, rest && i === items.length - 1 ? undefined : label),
      }))} />
    </>;
  }

  const rowHeight = 26;
  const min = Math.min(0, ...values), max = Math.max(0, ...values), span = max - min || 1;
  const zero = -min / span;
  return <div className="easel-bars">
    <div className="easel-labels">{items.map(({ label }, i) => <span key={i} title={label}>{label}</span>)}</div>
    <svg width="100%" height={items.length * rowHeight} aria-hidden="true">
      {min < 0 && <line className="easel-axis" x1={percent(zero)} x2={percent(zero)} y2="100%" />}
      {items.map(({ label, value }, i) => (
        <rect key={i} x={percent((Math.min(values[i]!, 0) - min) / span)} y={i * rowHeight + 7}
          width={percent(Math.abs(values[i]!) / span)} height="12" rx="3" fill={color(0)}>
          <title>{label} · {format(value, label)}</title>
        </rect>
      ))}
    </svg>
    <div className="easel-values">{items.map(({ label, value }, i) => {
      const number = format(value, label);
      return <span key={i} title={number}>{number}</span>;
    })}</div>
  </div>;
}

function TimelinePlot({ chart, format, title }: { chart: Timeline; format: Format; title: string }) {
  const { form, series, points, log } = chart, values = points.flatMap(p => p.values.filter(v => v !== null));
  const scale = log ? 1 : Math.max(Number.MIN_VALUE, ...values.map(Math.abs));
  const transform = (value: number) => log ? Math.log10(value) : value / scale;
  const unscale = (value: number) => log ? 10 ** value : value * scale;
  const scaled = values.map(transform);
  const min = Math.min(...scaled, ...(form === 'columns' ? [0] : []));
  const max = Math.max(...scaled, ...(form === 'columns' ? [0] : []));
  const y = (value: number) => max === min ? 82 : 150 - 136 * (value - min) / (max - min);

  const left = 100, width = 354, band = width / points.length;
  const first = points[0]!.time, last = points.at(-1)!.time;
  const temporal = first !== null && last !== null && last > first && Number.isFinite(last - first) && points.every(p => p.time !== null);
  const x = (i: number) => {
    if (form === 'columns' || points.length === 1) return left + band * (i + 0.5);
    const fraction = temporal ? (points[i]!.time! - first) / (last - first) : i / (points.length - 1);
    return left + width * fraction;
  };
  const ticks = min === max ? [min] : [min, (min + max) / 2, max];
  const labels = points.length > 3 ? [0, Math.floor(points.length / 2), points.length - 1] : points.map((_, i) => i);
  const barWidth = Math.min(36, band * 0.78 / series.length);
  const zero = y(0);

  return <>
    <svg className="easel-timeline" viewBox="0 0 480 182" role="img" aria-label={title}>
      {ticks.map(tick => <g key={tick}>
        <line className="easel-axis" x1={left} x2={left + width} y1={y(tick)} y2={y(tick)} />
        <text x={left - 8} y={y(tick)} dominantBaseline="middle" textAnchor="end">{format(unscale(tick))}</text>
      </g>)}
      {labels.map((index, i) => {
        const { label } = points[index]!;
        return <text key={index} x={x(index)} y="174" textAnchor={i === 0 ? 'start' : i === labels.length - 1 ? 'end' : 'middle'}>
          {label.length > 12 ? label.slice(0, 11) + '…' : label}
        </text>;
      })}
      {series.map((name, s) => {
        let path = '', gap = true;
        const marks = points.map(({ label, values }, i) => {
          const value = values[s];
          if (value == null) { gap = true; return null; }
          const px = x(i), py = y(transform(value));
          const detail = <title>{label} · {name} · {format(value, label + ' · ' + name)}</title>;
          if (form === 'columns') return <rect key={i} x={px + (s - series.length / 2) * barWidth}
            y={Math.min(py, zero)} width={Math.max(0.8, barWidth - 1)} height={Math.max(1, Math.abs(zero - py))} rx="1">{detail}</rect>;
          path += `${gap ? 'M' : 'L'}${px} ${py} `;
          gap = false;
          return <circle key={i} cx={px} cy={py} r="3">{detail}</circle>;
        });
        return <g key={name} fill={color(s)}>
          {form === 'line' && <path d={path} fill="none" stroke={color(s)} strokeWidth="2" vectorEffect="non-scaling-stroke" />}
          {marks}
        </g>;
      })}
    </svg>
    {series.length > 1 && <Legend items={series.map(label => ({ label }))} />}
  </>;
}

export function EaselCard({ b }: { b: Extract<Block, { k: 'chart' }> }) {
  const t = useT(), id = useId(), locale = language();
  const title = b.title || t('easel.chart');
  const { chart, summary } = b;
  const displayValues = new Map(summary.flatMap(line => {
    const split = line.lastIndexOf(': ');
    return split < 0 ? [] : [[line.slice(0, split), line.slice(split + 2)] as const];
  }));
  const format: Format = (value, label) => (label && displayValues.get(label)) || formatEaselValue(value, chart?.unit ?? '', locale);
  return <figure className="cd easel" aria-labelledby={id}>
    <figcaption id={id}>{title}</figcaption>
    {chart ? ('items' in chart ? <ComparisonPlot chart={chart} format={format} /> : <TimelinePlot chart={chart} format={format} title={title} />)
      : <ul className="easel-summary">{summary.map((line, i) => <li key={i}>{line}</li>)}</ul>}
  </figure>;
}
