import { post, reason } from '../api';

export const restartLabels = {
  checking: 'restartChecking',
  restarting: 'restartWorking',
  ready: 'restartReady',
  partial: 'restartPartial',
  active_transfer: 'restartActive',
  revision_changed: 'restartChanged',
  invalid_directory: 'restartInvalidPath',
  deployment_changed: 'restartDeployment',
  restored: 'restartRestored',
  restart_busy: 'restartBusy',
  restart_unavailable: 'restartUnavailable',
  failed: 'restartFailed',
  timeout: 'restartTimeout',
} as const;
export type RestartState = keyof typeof restartLabels;

export function canRestart(available: boolean | undefined, dirty: boolean, busy: boolean) {
  return !!available && !dirty && !busy;
}

export function receipt(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  return Array.from(bytes, value => value.toString(16).padStart(2, '0')).join('');
}

async function bounded<T>(signal: AbortSignal, ms: number, fn: (s: AbortSignal) => Promise<T>) {
  const controller = new AbortController();
  const abort = () => controller.abort();
  if (signal.aborted) throw new DOMException('Aborted', 'AbortError');
  signal.addEventListener('abort', abort, { once: true });
  const timer = setTimeout(abort, ms);
  try { return await fn(controller.signal); }
  finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', abort);
  }
}

const delay = (ms: number, signal: AbortSignal) => new Promise<void>(resolve => {
  const finish = () => {
    clearTimeout(timer);
    signal.removeEventListener('abort', finish);
    resolve();
  };
  const timer = setTimeout(finish, ms);
  signal.addEventListener('abort', finish, { once: true });
});

// Never replay a restart if the first response is lost. Only poll readiness
// with the ephemeral receipt. No session survives a successful restart.
export async function applyRestart(revision: string, ticket: string, signal: AbortSignal,
  update: (state: RestartState) => void, wait = delay, raiseWatchLimit = false, authorize?:number[]): Promise<RestartState> {
  const end = Date.now() + 210000;
  update('checking');
  try {
    const result = await bounded(signal, 12000, s => post<{accepted: boolean}>(
      'admin/settings/restart', { revision, receipt: ticket, ...(authorize ? {authorize_watches:authorize}:{}), ...(raiseWatchLimit ? { raise_watch_limit: true } : {}) }, s));
    if (!result.accepted) return 'failed';
  } catch (error) {
    const code = reason(error);
    if (code === 'precondition_failed') return 'revision_changed';
    if (code === 'restart_busy' || code === 'restart_unavailable') return code;
    if (!['network_error', 'restart_unconfirmed', 'storage_failure'].includes(code)) return 'failed';
  }

  let progress: RestartState = 'checking';
  while (!signal.aborted && Date.now() < end) {
    await wait(1600, signal);
    if (signal.aborted || Date.now() >= end) break;
    try {
      const result = await bounded(signal, 4500, async s => {
        const res = await fetch('./readyz', { signal: s, credentials: 'omit', redirect: 'error', cache: 'no-store',
          headers: { 'X-NFM-Restart': ticket } });
        if (!res.ok) return;
        return await res.json() as {status?: string; restart?: string};
      });
      if (result?.status !== 'ok' || !result.restart ||
          !Object.hasOwn(restartLabels, result.restart)) continue;
      const current = result.restart as RestartState;
      if (current !== 'checking' && current !== 'restarting') return current;
      if (progress !== current) { progress = current; update(current); }
    } catch { /* The local proxy can briefly lose its upstream during restart. */ }
  }
  return 'timeout';
}
