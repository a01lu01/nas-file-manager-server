import { useEffect, useState } from 'react';
import { RefreshCw, RotateCcw } from 'lucide-react';
import { query, reason, request } from './api';
import { CopyValue } from './ApiGuide';
import { type Application } from './api-scope';
import { Empty, ErrorMessage } from './components';
import { StatusBadge } from './admin-ui';
import { type Language, type Translate } from './i18n';

export interface ApplicationCallRecord {
  request_id: string;
  timestamp_ms: number;
  application_id?: string;
  auth_kind?: string;
  method: string;
  path: string;
  operation: string;
  root_id?: string;
  stage?: string;
  status: number;
  outcome: 'ok' | 'error';
  duration_ms: number;
  error_code?: string;
  error_field?: string;
  permission_cause?: string;
  hint?: string;
}

export interface ApplicationCallsResponse {
  calls: ApplicationCallRecord[];
  capacity: number;
  returned: number;
  total_count: number;
}

const KNOWN_OPERATIONS = [
  'oa_intake', 'oa_reference', 'oa_attachment', 'temporary_grant', 'transfer_issue', 'transfer_revoke', 'direct_transfer',
  'upload_register',
  'upload_chunk',
  'upload_complete',
  'upload_cancel',
  'upload_status',
  'upload_list',
  'files_list', 'files_search', 'files_archive',
  'training_info', 'training_cover', 'training_play', 'training_records', 'training_progress',
  'account_expiration', 'account_last-login', 'group_manage', 'account_notifications', 'account_query',
  'files_stat',
  'files_read',
  'directory_create',
  'job_delete',
  'job_copy',
  'job_move',
  'job_status',
  'roots_list',
  'capabilities',
  'nas_status',
  'account_create', 'account_batch_create', 'account_group', 'account_state', 'account_profile', 'account_notice_retry',
  'share_create',
  'share_list',
  'share_delete',
] as const;

const KNOWN_STAGES = new Set([
  'auth',
  'authorize',
  'register',
  'open_temp',
  'write_chunk',
  'commit',
  'readback',
  'cancel',
  'status',
  'list', 'search', 'archive',
  'stat',
  'read',
  'filesystem',
]);

const KNOWN_CAUSES = new Set([
  'application_grant',
  'mount_unavailable',
  'read_only_root',
  'service_account_fs',
  'unknown',
]);

const KNOWN_HINTS = new Set([
  'check_app_grant',
  'check_mount_sync',
  'check_read_only_root',
  'check_temp_file_acl',
  'check_service_account_acl',
  'check_stage_and_acl',
]);

function parseLocalDateTimeMS(value: string): number | undefined {
  if (!value) return undefined;
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : undefined;
}

function formatTimestamp(ms: number, language: Language): string {
  try {
    return new Intl.DateTimeFormat(language, {
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    }).format(ms);
  } catch {
    return new Date(ms).toISOString();
  }
}

function labelForOperation(operation: string, t: Translate): string {
  const key = 'apiCallOp_' + operation;
  const translated = t(key);
  return translated === key ? operation : translated;
}

function labelForStage(stage: string, t: Translate): string {
  return KNOWN_STAGES.has(stage) ? t('apiCallStage_' + stage) : stage;
}

function labelForCause(cause: string, t: Translate): string {
  return KNOWN_CAUSES.has(cause) ? t('apiCallCause_' + cause) : cause;
}

function labelForHint(hint: string, t: Translate): string {
  return KNOWN_HINTS.has(hint) ? t('apiCallHint_' + hint) : hint;
}

export function ApiCalls({ applications, t, language, initialData }: {
  applications: Application[];
  t: Translate;
  language: Language;
  initialData?: ApplicationCallsResponse;
}) {
  const [applicationID, setApplicationID] = useState('');
  const [requestID, setRequestID] = useState('');
  const [operation, setOperation] = useState('');
  const [outcome, setOutcome] = useState<'all' | 'ok' | 'error'>('all');
  const [fromLocal, setFromLocal] = useState('');
  const [throughLocal, setThroughLocal] = useState('');
  const [reloadTick, setReloadTick] = useState(0);
  const [loading, setLoading] = useState(!initialData);
  const [errorCode, setErrorCode] = useState('');
  const [data, setData] = useState<ApplicationCallsResponse | undefined>(initialData);

  const fromMS = parseLocalDateTimeMS(fromLocal);
  const throughMS = parseLocalDateTimeMS(throughLocal);
  const invalidTimeRange = fromMS !== undefined && throughMS !== undefined && fromMS > throughMS;

  useEffect(() => {
    if (initialData && reloadTick === 0 && !applicationID && !requestID && !operation && outcome === 'all' && !fromLocal && !throughLocal) {
      return;
    }
    if (invalidTimeRange) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setErrorCode('');
    const params: Record<string, string> = { outcome, limit: '100' };
    if (applicationID) params.application_id = applicationID;
    if (requestID.trim()) params.request_id = requestID.trim();
    if (operation) params.operation = operation;
    if (fromMS !== undefined) params.from_ms = String(fromMS);
    if (throughMS !== undefined) params.through_ms = String(throughMS);

    request<ApplicationCallsResponse>('admin/application-calls?' + query(params), { signal: controller.signal })
      .then(result => {
        if (!controller.signal.aborted) {
          setData(result);
          setLoading(false);
        }
      })
      .catch(error => {
        if (controller.signal.aborted) return;
        setErrorCode(reason(error));
        setLoading(false);
      });

    return () => controller.abort();
  }, [applicationID, requestID, operation, outcome, fromLocal, throughLocal, fromMS, throughMS, invalidTimeRange, reloadTick, initialData]);

  const resetFilters = () => {
    setApplicationID('');
    setRequestID('');
    setOperation('');
    setOutcome('all');
    setFromLocal('');
    setThroughLocal('');
  };

  const calls = data?.calls ?? [];
  const hasFilters = Boolean(applicationID || requestID || operation || outcome !== 'all' || fromLocal || throughLocal);

  return <section className="api-card api-calls">
    <div className="api-applications-header">
      <div>
        <h2>{t('apiCallsTitle')}</h2>
        <p className="api-help">{t('apiCallsHelp')}</p>
        {data ? <small className="api-help">{t('apiCallsSummary')} · {data.total_count} / {data.capacity}</small> : null}
      </div>
      <div className="api-actions">
        {hasFilters ? <button className="text-button" type="button" onClick={resetFilters}>
          <RotateCcw size={15} aria-hidden="true" />{t('apiCallsClearFilters')}
        </button> : null}
        <button className="button" type="button" disabled={loading} onClick={() => setReloadTick(value => value + 1)}>
          <RefreshCw size={16} aria-hidden="true" />{t('refresh')}
        </button>
      </div>
    </div>

    <div className="api-control-row api-calls-filters">
      <label>{t('apiCallsAppFilter')}
        <select value={applicationID} onChange={event => setApplicationID(event.target.value)}>
          <option value="">{t('apiCallsAllApps')}</option>
          {applications.map(app => <option key={app.id} value={app.id}>{app.label} ({app.id})</option>)}
          <option value="unknown">unknown</option>
        </select>
      </label>
      <label>{t('apiCallsOperation')}
        <select value={operation} onChange={event => setOperation(event.target.value)}>
          <option value="">{t('apiCallsAllOps')}</option>
          {KNOWN_OPERATIONS.map(op => <option key={op} value={op}>{labelForOperation(op, t)} ({op})</option>)}
        </select>
      </label>
      <label>{t('apiCallsOutcome')}
        <select value={outcome} onChange={event => setOutcome(event.target.value as 'all' | 'ok' | 'error')}>
          <option value="all">{t('apiCallsOutcome_all')}</option>
          <option value="ok">{t('apiCallsOutcome_ok')}</option>
          <option value="error">{t('apiCallsOutcome_error')}</option>
        </select>
      </label>
      <label>{t('apiCallsRequestId')}
        <input type="search" value={requestID} placeholder={t('apiCallsRequestIdPlaceholder')}
          onChange={event => setRequestID(event.target.value)} />
      </label>
      <label>{t('apiCallsFrom')}
        <input type="datetime-local" value={fromLocal} onChange={event => setFromLocal(event.target.value)} />
      </label>
      <label>{t('apiCallsThrough')}
        <input type="datetime-local" value={throughLocal} onChange={event => setThroughLocal(event.target.value)} />
      </label>
    </div>

    {invalidTimeRange ? <p role="alert" className="api-result api-result-error">{t('apiCallsTimeRangeError')}</p> : null}
    {errorCode ? <div className="api-actions">
      <ErrorMessage code={errorCode} t={t} />
      <button className="button" type="button" onClick={() => setReloadTick(value => value + 1)}>{t('retry')}</button>
    </div> : null}
    {loading && !data ? <Empty loading>{t('loading')}</Empty> : null}
    {!loading && !errorCode && !invalidTimeRange && calls.length === 0 ? <p className="api-empty">{t('apiCallsEmpty')}</p> : null}

    {calls.length > 0 ? <div className="monitor-table-wrap api-call-table-wrap">
      <table className="monitor-data-table api-call-table" aria-label={t('apiCallsTitle')}>
        <thead>
          <tr>
            {['apiCallsOperation', 'apiCallsAppFilter', 'apiCallsOutcome', 'apiCallsTime', 'apiCallsRequestId']
              .map(key => <th key={key} scope="col">{t(key)}</th>)}
          </tr>
        </thead>
        <tbody>
          {calls.map(item => <tr key={item.request_id + '-' + item.timestamp_ms}>
            <td data-label={t('apiCallsOperation')}>
              <div className="api-call-cell">
                <strong>{labelForOperation(item.operation, t)}</strong>
                <code>{item.method} {item.path}</code>
                {item.stage && <small>{t('apiCallsStage')} · {labelForStage(item.stage, t)} <code>{item.stage}</code></small>}
              </div>
            </td>
            <td data-label={t('apiCallsAppFilter')}>
              <div className="api-call-cell">
                <code>{item.application_id || '—'}</code>
                {item.root_id && <small>{t('apiCallsRoot')} · <code>{item.root_id}</code></small>}
              </div>
            </td>
            <td className="api-call-status" data-label={t('apiCallsOutcome')}>
              <div className="api-call-cell">
                <StatusBadge tone={item.outcome === 'error' ? 'danger' : 'ok'}>
                  {item.status} · {t('apiCallsOutcome_' + item.outcome)}
                </StatusBadge>
                {item.error_code && <code>{item.error_code}{item.error_field && ' · ' + item.error_field}</code>}
                {item.permission_cause && <small>{t('apiCallsCause')} · {labelForCause(item.permission_cause, t)}
                  {' '}<code>{item.permission_cause}</code></small>}
                {item.hint && <small>{t('apiCallsHint')} · {labelForHint(item.hint, t)}</small>}
              </div>
            </td>
            <td data-label={t('apiCallsTime')}>
              <div className="api-call-cell">
                <span>{formatTimestamp(item.timestamp_ms, language)}</span>
                <small>{t('apiCallsDuration')} · {item.duration_ms} ms</small>
              </div>
            </td>
            <td data-label={t('apiCallsRequestId')}>
              <div className="api-call-req">
                <code>{item.request_id}</code>
                <CopyValue value={item.request_id} label={t('apiCallsCopyRequestId')} t={t} />
              </div>
            </td>
          </tr>)}
        </tbody>
      </table>
    </div> : null}
  </section>;
}
