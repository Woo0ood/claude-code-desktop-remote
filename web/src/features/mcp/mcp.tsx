import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect } from 'react';
import { ApiError } from '../../api/errors';
import { call } from '../../api/http';
import type { SlimSession } from '../../api/types';
import { language } from '../../domain/prefs';
import { useT, type Key } from '../../i18n';
import { Button } from '../../ui/button';
import { Fold } from '../../ui/fold';
import './mcp.css';

type Connector = {
  name: string;
  status: 'connected' | 'failed' | 'signIn' | 'disabled' | 'unknown';
  toolCount: number | null;
};
type Action = 'reconnect' | 'enable';
type Result = { signIn?: boolean; queued?: boolean };
const PATH = '/api/ext/mcp';
const CHANGE_ERRORS: Record<string, Key> = { MCP_CHANGED: 'mcp.changed', BAD_CWD: 'error.BAD_CWD' };
const STATUS: Record<Connector['status'], Key> = {
  connected: 'mcp.status.connected', failed: 'mcp.status.failed', signIn: 'mcp.status.signIn',
  disabled: 'mcp.status.disabled', unknown: 'mcp.status.unknown',
};

function ConnectorRow({ id, connector }: { id: string; connector: Connector }) {
  const t = useT(), client = useQueryClient();
  const change = useMutation({
    networkMode: 'always',
    mutationFn: (action: Action) => call<Result>(`${PATH}/${action}`, {
      body: { id, name: connector.name, ...(action === 'enable' ? { on: true } : {}) }, timeoutMs: 35_000,
    }),
    onSettled: () => client.invalidateQueries({ queryKey: ['mcp', id] }),
  });
  const status = change.data?.signIn && connector.status !== 'connected' ? 'signIn' : connector.status;
  const action = status === 'failed' ? 'reconnect' : status === 'disabled' ? 'enable' : null;
  const waiting = change.data?.queued && action === change.variables;
  return (
    <li>
      <div className="ln mcp-row">
        <span className="mcp-dot" data-status={status} aria-hidden="true" />
        <span className="grow">
          <b>{connector.name}</b>
          <small>{t(STATUS[status])}{connector.toolCount !== null && <> · {t(connector.toolCount === 1 ? 'mcp.tool' : 'mcp.tools', { n: connector.toolCount.toLocaleString(language()) })}</>}</small>
        </span>
        {action && <Button small busy={change.isPending} aria-label={t(action === 'reconnect' ? 'mcp.reconnectName' : 'mcp.enableName', { name: connector.name })} onClick={() => change.mutate(action)}>{t(action === 'reconnect' ? 'mcp.reconnect' : 'mcp.enable')}</Button>}
      </div>
      {waiting && <p className="hint mcp-notice" role="status">{t('mcp.queued')}</p>}
      {change.isSuccess && !waiting && action && <p className="hint mcp-notice" role="status">{t('mcp.sent')}</p>}
      {change.isError && <p className="err mcp-notice" role="alert">{t(
        (change.error instanceof ApiError && CHANGE_ERRORS[change.error.failure.code ?? '']) || 'mcp.changeError',
      )}</p>}
    </li>
  );
}

export function ConnectorsSection({ s }: { s: SlimSession }) {
  const t = useT(), client = useQueryClient();
  const query = useQuery({
    queryKey: ['mcp', s.id], retry: false,
    queryFn: ({ signal }) => call<{ connectors: Connector[]; notRunning?: boolean }>(`${PATH}?id=${encodeURIComponent(s.id)}`, { signal }),
  });
  useEffect(() => { void client.invalidateQueries({ queryKey: ['mcp', s.id] }); }, [client, s.id, s.running]);
  const connectors = query.data?.connectors ?? [];
  const failing = connectors.some(c => c.status === 'failed' || c.status === 'signIn');
  const summary = query.isSuccess && !query.data.notRunning ? <>{failing && <span className="mcp-dot" data-status="failed" aria-label={t('mcp.attention')} />}{connectors.length.toLocaleString(language())}</> : undefined;
  return (
    <Fold label={t('mcp.title')} className="mcp" summary={summary}>
      {(query.isPending || query.isError || !connectors.length) && <div className="fd">
        {query.isPending && <p className="hint" role="status">{t('mcp.loading')}</p>}
        {query.isError && <>
          <p className="err" role="status">{t('mcp.readError')}</p>
          <Button small onClick={() => void query.refetch()} disabled={query.isFetching}>{t('ui.retry')}</Button>
        </>}
        {query.isSuccess && !connectors.length && <p className="hint">{t(query.data.notRunning ? 'mcp.notRunning' : 'mcp.empty')}</p>}
      </div>}
      {!!connectors.length && <ul role="list" aria-label={t('mcp.title')}>
        {connectors.map(connector => <ConnectorRow key={connector.name} connector={connector} id={s.id} />)}
      </ul>}
    </Fold>
  );
}
