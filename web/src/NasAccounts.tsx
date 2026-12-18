import { useEffect, useRef, useState, type FormEvent } from 'react';
import { FolderLock, ListChecks, RefreshCw, RotateCcw, Search, ShieldCheck, StopCircle, UserCog, UserPlus, Users, X } from 'lucide-react';
import { post, query, reason, request } from './api';
import { NasFileACL, type ACLRoot } from './NasFileACL';
import { Empty, ErrorMessage, Modal } from './components';
import type { Translate } from './i18n';

interface Account { id: string; name: string; groups: string[]; state?: string }
interface Capabilities { operations?: string[]; acl_roots?: ACLRoot[]; user_prefix: string; groups?: string[]; shares?: string[]; welcome_mail: boolean; welcome_mail_includes_password: boolean }
interface AccountPage { items: Account[]; next_offset?: number }
interface Opening { state: string; account?: Account; mail: string; error_code?: string }
interface ACLEntry { name: string; type: 'user' | 'group'; permission: string }
interface ACL { revision: string; entries: ACLEntry[] }
interface BatchShareInput { share: string; permission: string }
interface BatchEntryInput { username: string; password: string; email?: string; description?: string; groups?: string[]; shares?: BatchShareInput[] }
interface BatchPreviewItem { index: number; username: string; status: 'ready' | 'blocked'; issues?: string[] }
interface BatchPreviewResult { valid: boolean; total: number; ready: number; blocked: number; items: BatchPreviewItem[] }
interface BatchItem {
  id: string;
  batch_id: string;
  position: number;
  username: string;
  email?: string;
  description?: string;
  groups?: string[];
  shares?: BatchShareInput[];
  state: string;
  account_id?: string;
  account_step: string;
  groups_step: string;
  shares_step: string;
  mail_step: string;
  error_code?: string;
  created_ms: number;
  updated_ms: number;
}
interface AccountBatch {
  id: string;
  state: string;
  cancel_requested: boolean;
  total_items: number;
  completed_items: number;
  failed_items: number;
  created_ms: number;
  updated_ms: number;
  items?: BatchItem[];
}

export default function NasAccounts({ t }: { t: Translate }) {
  const [capabilities, setCapabilities] = useState<Capabilities>();
  const [page, setPage] = useState<AccountPage>();
  const [error, setError] = useState('');
  const [reload, setReload] = useState(0);
  const [offset, setOffset] = useState(0);
  const [search, setSearch] = useState('');
  const [term, setTerm] = useState('');
  const [create, setCreate] = useState(false);
  const [batchCreate, setBatchCreate] = useState(false);
  const [batchReload, setBatchReload] = useState(0);
  const [edit, setEdit] = useState<Account>();
  const [share, setShare] = useState('');
  const [opening, setOpening] = useState<Opening>();

  useEffect(() => {
    const operation = new AbortController();
    request<Capabilities>('nas/accounts/capabilities', { signal: operation.signal })
      .then(value => { if (!operation.signal.aborted) setCapabilities(value); })
      .catch(value => { if (!operation.signal.aborted) setError(reason(value)); });
    return () => operation.abort();
  }, []);

  const available = capabilities != null;
  useEffect(() => {
    if (!available) return;
    const operation = new AbortController();
    request<AccountPage>('nas/accounts?' + query({ q: term, offset: String(offset) }), { signal: operation.signal })
      .then(value => { if (!operation.signal.aborted) setPage(value); })
      .catch(value => { if (!operation.signal.aborted) { setPage(undefined); setError(reason(value)); } });
    return () => operation.abort();
  }, [available, term, offset, reload]);

  function refresh() {
    setError('');
    setPage(undefined);
    setReload(value => value + 1);
  }

  return (
    <div className="settings-stack">
      <div className="settings-inline-hint">
        <ShieldCheck size={16} aria-hidden="true" />
        <span>{t('settingsAccountsHint')}</span>
      </div>

      {error ? <ErrorMessage code={error} t={t} /> : null}

      {capabilities ? (
        <>
          <section className="settings-card">
            <div className="settings-card-header">
              <div className="settings-card-title">
                <Users size={18} aria-hidden="true" />
                <div>
                  <h3>{t('nasAccounts')}</h3>
                </div>
              </div>
              <div className="settings-badge-row">
                <button
                  className="button"
                  type="button"
                  onClick={() => setBatchCreate(true)}
                >
                  <ListChecks size={16} aria-hidden="true" />
                  {t('nasBatchCreate')}
                </button>
                <button
                  className="primary"
                  type="button"
                  onClick={() => {
                    setOpening(undefined);
                    setCreate(true);
                  }}
                >
                  <UserPlus size={16} aria-hidden="true" />
                  {t('nasAccountCreate')}
                </button>
              </div>
            </div>

            <div className="settings-card-body">
              <form
                className="settings-account-toolbar"
                onSubmit={event => {
                  event.preventDefault();
                  setTerm(search.trim());
                  setOffset(0);
                  refresh();
                }}
              >
                <div className="search settings-account-search">
                  <Search size={16} aria-hidden="true" />
                  <input
                    aria-label={t('search')}
                    placeholder={t('settingsSearchAccounts')}
                    value={search}
                    onChange={event => setSearch(event.target.value)}
                  />
                  {search ? (
                    <button
                      type="button"
                      className="icon-button settings-search-clear"
                      aria-label={t('clearSelection')}
                      onClick={() => {
                        setSearch('');
                        if (term) {
                          setTerm('');
                          setOffset(0);
                          refresh();
                        }
                      }}
                    >
                      <X size={14} aria-hidden="true" />
                    </button>
                  ) : null}
                </div>
                <button className="button" type="submit">{t('search')}</button>
              </form>

              {opening ? (
                <p className="notice settings-item-notice" role="status">
                  {t('nasOpening_' + opening.state)} · {t('nasMail_' + opening.mail)}
                </p>
              ) : null}

              {page?.items.length ? (
                <ul className="settings-account-list">
                  {page.items.map(account => (
                    <li className="settings-account-row" key={account.id}>
                      <div className="settings-account-info">
                        <span className="settings-avatar" aria-hidden="true">
                          {(account.name[0] || '?').toUpperCase()}
                        </span>
                        <div className="settings-account-meta">
                          <strong>{account.name}</strong>
                          {account.groups.length > 0 ? (
                            <div className="settings-badge-row">
                              {account.groups.map(group => (
                                <span className="settings-badge" key={group}>{group}</span>
                              ))}
                            </div>
                          ) : null}
                        </div>
                      </div>
                      <button type="button" className="button" onClick={() => setEdit(account)}>
                        <UserCog size={15} aria-hidden="true" />
                        {t('nasAccountEdit')}
                      </button>
                    </li>
                  ))}
                </ul>
              ) : error ? null : (
                <Empty loading={!page}>{t(page ? 'noMatch' : 'loading')}</Empty>
              )}

              {offset || page?.next_offset ? (
                <div className="settings-pager">
                  <button
                    type="button"
                    className="button"
                    disabled={!offset}
                    onClick={() => {
                      setOffset(0);
                      refresh();
                    }}
                  >
                    {t('nasFirstPage')}
                  </button>
                  <button
                    type="button"
                    className="button"
                    disabled={!page?.next_offset}
                    onClick={() => {
                      setOffset(page?.next_offset ?? 0);
                      refresh();
                    }}
                  >
                    {t('loadMore')}
                  </button>
                </div>
              ) : null}
            </div>
          </section>

          {capabilities.shares?.length ? (
            <section className="settings-card">
              <div className="settings-card-header">
                <div className="settings-card-title">
                  <FolderLock size={18} aria-hidden="true" />
                  <div>
                    <h3>
                      {t('nasSharePermissions')}
                      <span className="settings-count-pill">{capabilities.shares.length}</span>
                    </h3>
                    <p className="settings-card-desc">{t('settingsSharesHint')}</p>
                  </div>
                </div>
              </div>
              <div className="settings-card-body">
                <ul className="settings-share-perm-grid">
                  {capabilities.shares.map(name => (
                    <li className="settings-share-perm-item" key={name}>
                      <div className="settings-share-perm-name">
                        <FolderLock size={16} aria-hidden="true" />
                        <span>{name}</span>
                      </div>
                      <button type="button" className="button" onClick={() => setShare(name)}>
                        {t('settingsManagePermissions')}
                      </button>
                    </li>
                  ))}
                </ul>
              </div>
            </section>
          ) : null}

          <BatchList reload={batchReload} t={t} onUpdated={refresh} />
          {capabilities.acl_roots?.length ? <NasFileACL roots={capabilities.acl_roots} groups={capabilities.groups ?? []} t={t} /> : null}
          {create ? (
            <OpenAccount
              capabilities={capabilities}
              t={t}
              close={() => setCreate(false)}
              done={result => {
                setOpening(result);
                setCreate(false);
                refresh();
              }}
            />
          ) : null}
          {batchCreate ? (
            <BatchOnboarding
              t={t}
              close={() => setBatchCreate(false)}
              done={() => {
                setBatchCreate(false);
                setBatchReload(value => value + 1);
                refresh();
              }}
            />
          ) : null}
          {edit ? (
            <EditAccount
              initial={edit}
              groups={capabilities.groups ?? []}
              canChangeState={capabilities.operations?.includes('state') === true}
              t={t}
              close={() => {
                setEdit(undefined);
                refresh();
              }}
            />
          ) : null}
          {share ? <SharePermissions key={share} name={share} t={t} close={() => setShare('')} /> : null}
        </>
      ) : error ? null : (
        <Empty loading>{t('loading')}</Empty>
      )}
    </div>
  );
}

function OpenAccount({ capabilities, t, close, done }: { capabilities: Capabilities; t: Translate; close: () => void; done: (value: Opening) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const key = useRef('');

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || key.current) return;
    const fields = new FormData(event.currentTarget);
    key.current = crypto.randomUUID();
    setBusy(true);
    setError('');
    try {
      const value = await post<Opening>(
        'nas/accounts',
        {
          username: fields.get('username'),
          password: fields.get('password'),
          email: fields.get('email'),
          description: fields.get('description'),
          groups: fields.getAll('group'),
        },
        undefined,
        key.current,
      );
      done(value);
    } catch (failure) {
      setError(reason(failure));
      if (['permission_denied', 'invalid_request', 'conflict'].includes(reason(failure))) key.current = '';
    } finally {
      setBusy(false);
    }
  }

  async function lookup() {
    if (busy || !key.current) return;
    setBusy(true);
    setError('');
    try {
      done(await request<Opening>('nas/account-openings', { headers: { 'Idempotency-Key': key.current } }));
    } catch (failure) {
      setError(reason(failure));
      if (reason(failure) === 'not_found') key.current = '';
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal title={t('nasAccountCreate')} t={t} busy={busy} onClose={close}>
      <form className="settings-modal-form" onSubmit={submit}>
        <label className="settings-field">
          <span>{t('username')}</span>
          <input name="username" required maxLength={64} autoComplete="off" placeholder={capabilities.user_prefix || t('nasUsernamePlaceholder')} />
        </label>
        <label className="settings-field">
          <span>{t('password')}</span>
          <input name="password" type="password" required maxLength={256} autoComplete="new-password" />
        </label>
        <div className="settings-grid-two">
          <label className="settings-field">
            <span>{t('nasEmail')}</span>
            <input name="email" type="email" maxLength={254} />
          </label>
          <label className="settings-field">
            <span>{t('nasDescription')}</span>
            <input name="description" maxLength={240} />
          </label>
        </div>

        {capabilities.groups?.length ? (
          <div className="settings-modal-group">
            <span className="settings-modal-label">{t('nasGroups')}</span>
            <div className="settings-check-grid">
              {capabilities.groups.map(group => (
                <label className="settings-check-chip" key={group}>
                  <input name="group" type="checkbox" value={group} />
                  <span>{group}</span>
                </label>
              ))}
            </div>
          </div>
        ) : null}

        {capabilities.welcome_mail ? (
          <p className="muted">{t(capabilities.welcome_mail_includes_password ? 'nasWelcomeWithPassword' : 'nasWelcome')}</p>
        ) : null}

        {error ? <ErrorMessage t={t} code={error} /> : null}

        <div className="modal-actions">
          <button type="button" className="button" disabled={busy} onClick={close}>{t('cancel')}</button>
          {key.current ? (
            <button type="button" className="primary" disabled={busy} onClick={() => { void lookup(); }}>
              {t('nasOpeningLookup')}
            </button>
          ) : (
            <button className="primary" disabled={busy}>{t(busy ? 'busy' : 'create')}</button>
          )}
        </div>
      </form>
    </Modal>
  );
}

function EditAccount({ initial, groups, canChangeState, t, close }: { initial: Account; groups: string[]; canChangeState: boolean; t: Translate; close: () => void }) {
  const [account, setAccount] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);
  const base = 'nas/accounts/' + encodeURIComponent(account.name);
  const [confirmState, setConfirmState] = useState<boolean>();

  async function update(endpoint: string, values: Record<string, unknown>) {
    if (busy) return;
    setBusy(true);
    setError('');
    setSaved(false);
    try {
      const next = await post<Account>(base + endpoint, { account_id: account.id, ...values });
      setAccount(current => ({ ...current, ...next }));
      setConfirmState(undefined);
      setSaved(true);
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal title={account.name} t={t} busy={busy} onClose={close}>
      <div className="settings-modal-form">
        {canChangeState ? <div className="settings-modal-group">
          <span className="settings-modal-label">{t('nasAccountState')}</span>
          {account.state ? <p>{t('nasAccountState_' + account.state)}</p> : null}
          {confirmState !== undefined ? <div className="settings-badge-row">
            <button type="button" className="button" disabled={busy} onClick={() => setConfirmState(undefined)}>{t('cancel')}</button>
            <button type="button" className="primary" disabled={busy} onClick={() => void update('/state', { enabled: confirmState })}>
              {t(confirmState ? 'nasAccountEnable' : 'nasAccountDisable')}
            </button>
          </div> : <div className="settings-badge-row">
            {account.state !== 'enabled' ? <button type="button" className="button" disabled={busy} onClick={() => setConfirmState(true)}>{t('nasAccountEnable')}</button> : null}
            {account.state !== 'disabled' ? <button type="button" className="button" disabled={busy} onClick={() => setConfirmState(false)}>{t('nasAccountDisable')}</button> : null}
          </div>}
        </div> : null}
        {groups.length ? (
          <div className="settings-modal-group">
            <span className="settings-modal-label">{t('nasGroups')}</span>
            <div className="settings-check-grid">
              {groups.map(group => (
                <label className="settings-check-chip" key={group}>
                  <input
                    type="checkbox"
                    disabled={busy}
                    checked={account.groups.includes(group)}
                    onChange={event => {
                      void update('/group', { group, member: event.target.checked });
                    }}
                  />
                  <span>{group}</span>
                </label>
              ))}
            </div>
          </div>
        ) : null}

        <form
          className="settings-modal-form"
          onSubmit={event => {
            event.preventDefault();
            const form = event.currentTarget;
            const fields = new FormData(form);
            const changes = Object.fromEntries(Array.from(fields).filter(([, value]) => value !== ''));
            form.reset();
            if (Object.keys(changes).length) void update('/profile', changes);
          }}
        >
          <div className="settings-grid-two">
            <label className="settings-field">
              <span>{t('nasEmail')}</span>
              <input name="email" type="email" maxLength={254} />
            </label>
            <label className="settings-field">
              <span>{t('nasDescription')}</span>
              <input name="description" maxLength={240} />
            </label>
          </div>
          <label className="settings-field">
            <span>{t('nasNewPassword')}</span>
            <input name="password" type="password" autoComplete="new-password" maxLength={256} />
          </label>
          {error ? <ErrorMessage t={t} code={error} /> : null}
          {saved ? <p className="notice settings-item-notice" role="status">{t('settingsSaved')}</p> : null}
          <div className="modal-actions">
            <button type="button" className="button" disabled={busy} onClick={close}>{t('close')}</button>
            <button className="primary" disabled={busy}>{t(busy ? 'busy' : 'save')}</button>
          </div>
        </form>
      </div>
    </Modal>
  );
}

function SharePermissions({ name, t, close }: { name: string; t: Translate; close: () => void }) {
  const [value, setValue] = useState<ACL>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [selected, setSelected] = useState<{ entry: ACLEntry; permission: string }>();
  const endpoint = 'nas/shares/' + encodeURIComponent(name) + '/permissions';

  useEffect(() => {
    const task = new AbortController();
    request<ACL>(endpoint, { signal: task.signal })
      .then(result => { if (!task.signal.aborted) setValue(result); })
      .catch(failure => { if (!task.signal.aborted) setError(reason(failure)); });
    return () => task.abort();
  }, [endpoint]);

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!value || !selected || busy) return;
    setBusy(true);
    setError('');
    try {
      setValue(await post<ACL>(endpoint, { revision: value.revision, entry: { ...selected.entry, permission: selected.permission } }));
      setSelected(undefined);
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal title={t('nasSharePermissions') + ' · ' + name} t={t} busy={busy} onClose={close}>
      {error ? <ErrorMessage t={t} code={error} /> : null}
      {value ? (
        <form onSubmit={save}>
          {value.entries.length ? (
            <ul className="settings-acl-list">
              {value.entries.map(entry => (
                <li key={entry.type + ':' + entry.name} className="settings-acl-row">
                  <div className="settings-acl-subject">
                    <strong>{entry.name}</strong>
                    <span className="settings-badge">{t('nasSubject_' + entry.type)}</span>
                  </div>
                  <select
                    aria-label={entry.name}
                    disabled={busy}
                    value={selected?.entry === entry ? selected.permission : entry.permission}
                    onChange={event => setSelected({ entry, permission: event.target.value })}
                  >
                    <option value="ro">{t('nasPermission_ro')}</option>
                    <option value="rw">{t('nasPermission_rw')}</option>
                    <option value="na">{t('nasPermission_na')}</option>
                  </select>
                </li>
              ))}
            </ul>
          ) : (
            <Empty>{t('noMatch')}</Empty>
          )}
          <div className="modal-actions">
            <button type="button" className="button" disabled={busy} onClick={close}>{t('close')}</button>
            <button className="primary" disabled={busy || !selected}>{t(busy ? 'busy' : 'save')}</button>
          </div>
        </form>
      ) : error ? null : (
        <Empty loading>{t('loading')}</Empty>
      )}
    </Modal>
  );
}

function parseBatchRows(raw: string): BatchEntryInput[] {
  const lines = raw.split(/\r?\n/).map(line => line.trim()).filter(Boolean);
  const entries: BatchEntryInput[] = [];
  for (let i = 0; i < lines.length; i++) {
    const cols = (lines[i].includes('\t') ? lines[i].split('\t') : lines[i].split(',')).map(c => c.trim());
    if (i === 0 && cols[0]?.toLowerCase() === 'username') continue;
    const [username = '', password = '', email = '', description = '', groupsRaw = '', sharesRaw = ''] = cols;
    const groups = groupsRaw ? groupsRaw.split(/[;|]/).map(item => item.trim()).filter(Boolean) : [];
    const shares: BatchShareInput[] = sharesRaw
      ? sharesRaw.split(/[;|]/).map(item => item.trim()).filter(Boolean).map(pair => {
          const [shareName, perm] = pair.split(':').map(part => part.trim());
          return { share: shareName, permission: perm || 'ro' };
        })
      : [];
    entries.push({ username, password, email, description, groups, shares });
  }
  return entries;
}

function BatchOnboarding({ t, close, done }: { t: Translate; close: () => void; done: (batch: AccountBatch) => void }) {
  const [raw, setRaw] = useState('');
  const [preview, setPreview] = useState<BatchPreviewResult>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const idempotencyKey = useRef('');

  async function runPreview() {
    if (busy) return;
    const items = parseBatchRows(raw);
    if (!items.length) {
      setError('invalid_request');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const result = await post<BatchPreviewResult>('nas/account-batches/preview', { items });
      setPreview(result);
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setBusy(false);
    }
  }

  async function submitBatch() {
    if (busy || !preview?.valid) return;
    const items = parseBatchRows(raw);
    if (!items.length) return;
    if (!idempotencyKey.current) idempotencyKey.current = crypto.randomUUID();
    setBusy(true);
    setError('');
    try {
      const batch = await post<AccountBatch>('nas/account-batches', { items }, undefined, idempotencyKey.current);
      done(batch);
    } catch (failure) {
      const code = reason(failure);
      setError(code);
      if (['permission_denied', 'invalid_request', 'idempotency_conflict'].includes(code)) idempotencyKey.current = '';
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal title={t('nasBatchTitle')} t={t} busy={busy} onClose={close}>
      <div className="settings-modal-form">
        <p className="muted">{t('nasBatchHint')}</p>
        <label className="settings-field">
          <textarea
            rows={6}
            value={raw}
            placeholder={t('nasBatchPlaceholder')}
            onChange={event => {
              setRaw(event.target.value);
              setPreview(undefined);
              idempotencyKey.current = '';
            }}
          />
        </label>
        {preview ? (
          <div className="settings-modal-group">
            <p className="notice settings-item-notice" role="status">
              {t('nasBatchSummary', { total: preview.total, ready: preview.ready, blocked: preview.blocked })}
            </p>
            <ul className="settings-account-list">
              {preview.items.map(item => (
                <li className="settings-account-row" key={item.index + ':' + item.username}>
                  <div className="settings-account-meta">
                    <strong>#{item.index + 1} · {item.username || '—'}</strong>
                    <div className="settings-badge-row">
                      <span className="settings-badge">{t('nasBatchStatus_' + item.status)}</span>
                      {(item.issues ?? []).map(issue => (
                        <span className="settings-badge" key={issue}>{t('nasBatchIssue_' + issue)}</span>
                      ))}
                    </div>
                  </div>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
        {error ? <ErrorMessage t={t} code={error} /> : null}
        <div className="modal-actions">
          <button type="button" className="button" disabled={busy} onClick={close}>{t('cancel')}</button>
          <button type="button" className="button" disabled={busy || !raw.trim()} onClick={() => { void runPreview(); }}>
            {t('nasBatchPreview')}
          </button>
          <button type="button" className="primary" disabled={busy || !preview?.valid} onClick={() => { void submitBatch(); }}>
            {t(busy ? 'busy' : 'nasBatchSubmit')}
          </button>
        </div>
      </div>
    </Modal>
  );
}

function BatchList({ reload, t, onUpdated }: { reload: number; t: Translate; onUpdated: () => void }) {
  const [batches, setBatches] = useState<AccountBatch[]>();
  const [expanded, setExpanded] = useState<Record<string, AccountBatch>>({});
  const [retryPasswords, setRetryPasswords] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [tick, setTick] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    request<{ items: AccountBatch[] }>('nas/account-batches', { signal: controller.signal })
      .then(value => { if (!controller.signal.aborted) { setBatches(value.items ?? []); setError(''); } })
      .catch(failure => { if (!controller.signal.aborted) setError(reason(failure)); });
    return () => controller.abort();
  }, [reload, tick]);

  const hasActive = (batches ?? []).some(batch => ['queued', 'running', 'stopping'].includes(batch.state));
  useEffect(() => {
    if (!hasActive) return;
    const timer = window.setTimeout(() => setTick(value => value + 1), 2500);
    return () => window.clearTimeout(timer);
  }, [hasActive, tick]);

  async function loadDetail(batchId: string) {
    try {
      const detail = await request<AccountBatch>('nas/account-batches/' + encodeURIComponent(batchId));
      setExpanded(prev => ({ ...prev, [batchId]: detail }));
    } catch (failure) {
      setError(reason(failure));
    }
  }

  async function cancelBatch(batchId: string) {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const detail = await post<AccountBatch>('nas/account-batches/' + encodeURIComponent(batchId) + '/cancel', {});
      setExpanded(prev => ({ ...prev, [batchId]: detail }));
      setTick(value => value + 1);
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setBusy(false);
    }
  }

  async function retryItem(batchId: string, item: BatchItem) {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const password = retryPasswords[item.id] ?? '';
      const payload = password ? { password } : {};
      const detail = await post<AccountBatch>(
        'nas/account-batches/' + encodeURIComponent(batchId) + '/items/' + encodeURIComponent(item.id) + '/retry',
        payload,
      );
      setExpanded(prev => ({ ...prev, [batchId]: detail }));
      setRetryPasswords(prev => { const next = { ...prev }; delete next[item.id]; return next; });
      setTick(value => value + 1);
      onUpdated();
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setBusy(false);
    }
  }

  if (!batches?.length && !error) return null;

  return (
    <section className="settings-card">
      <div className="settings-card-header">
        <div className="settings-card-title">
          <ListChecks size={18} aria-hidden="true" />
          <div><h3>{t('nasBatchHistory')}</h3></div>
        </div>
        <button type="button" className="button" disabled={busy} onClick={() => setTick(value => value + 1)}>
          <RefreshCw size={15} aria-hidden="true" />
          {t('refresh')}
        </button>
      </div>
      <div className="settings-card-body">
        {error ? <ErrorMessage code={error} t={t} /> : null}
        {batches?.length ? (
          <ul className="settings-account-list">
            {batches.map(batch => {
              const detail = expanded[batch.id];
              const active = ['queued', 'running', 'stopping'].includes(batch.state);
              return (
                <li className="settings-account-row" key={batch.id} style={{ flexDirection: 'column', alignItems: 'stretch', gap: '0.6rem' }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: '0.75rem', flexWrap: 'wrap' }}>
                    <div className="settings-account-meta">
                      <strong>{t('nasBatchState_' + batch.state)}</strong>
                      <span className="muted">
                        {t('nasBatchProgress', { completed: batch.completed_items, total: batch.total_items, failed: batch.failed_items })}
                      </span>
                    </div>
                    <div className="settings-badge-row">
                      {active ? (
                        <button type="button" className="button" disabled={busy} onClick={() => { void cancelBatch(batch.id); }}>
                          <StopCircle size={15} aria-hidden="true" />
                          {t('nasBatchCancel')}
                        </button>
                      ) : null}
                      <button
                        type="button"
                        className="button"
                        onClick={() => {
                          if (detail) {
                            setExpanded(prev => { const next = { ...prev }; delete next[batch.id]; return next; });
                          } else {
                            void loadDetail(batch.id);
                          }
                        }}
                      >
                        {t(detail ? 'nasBatchHideDetails' : 'nasBatchDetails')}
                      </button>
                    </div>
                  </div>
                  {detail?.items?.length ? (
                    <ul className="settings-account-list">
                      {detail.items.map(item => (
                        <li className="settings-account-row" key={item.id}>
                          <div className="settings-account-meta">
                            <strong>{item.username}</strong>
                            <div className="settings-badge-row">
                              <span className="settings-badge">{t('nasBatchState_' + item.state)}</span>
                              <span className="settings-badge">{t('nasBatchStepAccount')}: {item.account_step}</span>
                              <span className="settings-badge">{t('nasBatchStepGroups')}: {item.groups_step}</span>
                              <span className="settings-badge">{t('nasBatchStepShares')}: {item.shares_step}</span>
                              <span className="settings-badge">{t('nasBatchStepMail')}: {item.mail_step}</span>
                              {item.error_code ? <span className="settings-badge">{item.error_code}</span> : null}
                            </div>
                          </div>
                          {(item.state === 'failed' || item.state === 'stopped') ? (
                            <div className="settings-badge-row">
                              {item.account_step !== 'completed' ? (
                                <input
                                  type="password"
                                  autoComplete="new-password"
                                  placeholder={t('nasBatchRetryPassword')}
                                  value={retryPasswords[item.id] ?? ''}
                                  onChange={event => setRetryPasswords(prev => ({ ...prev, [item.id]: event.target.value }))}
                                />
                              ) : null}
                              <button type="button" className="button" disabled={busy} onClick={() => { void retryItem(batch.id, item); }}>
                                <RotateCcw size={14} aria-hidden="true" />
                                {t('nasBatchRetry')}
                              </button>
                            </div>
                          ) : null}
                        </li>
                      ))}
                    </ul>
                  ) : null}
                </li>
              );
            })}
          </ul>
        ) : (
          <Empty>{t('nasBatchEmpty')}</Empty>
        )}
      </div>
    </section>
  );
}
