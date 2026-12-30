import { parentOf, query, reason, request, type FileVideoBinding, type Job, type Listing } from '../api';
import { ACTIVE_JOBS } from '../tasks/task-model';

export const PAGE_SIZE = 200;
export interface Directory { root: string; path: string }

export function affectsFolder(job: Job, folder: Directory) {
  if (job.request.root_id !== folder.root) return false;
  const source = parentOf(job.request.source_path);
  return (job.kind !== 'copy' && folder.path === source)
    || (job.kind !== 'delete' && folder.path === job.request.target_parent);
}

// A refreshed directory can contain a new object under an old name. Never
// carry a destructive selection over to that replacement.
export function retainSelection(previous: Map<string, string>, page: Listing, append: boolean) {
  if (!previous.size) return previous;
  const versions = new Map(page.items.map(item => [item.name, item.version]));
  return new Map([...previous].filter(([name, version]) =>
    versions.get(name) === version || (append && !versions.has(name))));
}

export function mergePage(previous: Listing, page: Listing): Listing {
  const names = new Set(page.items.map(item => item.name));
  const mappings = { ...previous.video_mappings };
  for (const name of names) delete mappings[name];
  return {
    ...page,
    items: [...previous.items.filter(item => !names.has(item.name)), ...page.items],
    video_mappings: { ...mappings, ...page.video_mappings },
  };
}

// Mutation refreshes walk fresh cursors up to the depth the reader opened.
// Never publish intermediate pages: doing so collapses the scroll position.
export async function readDirectory(folder: Directory, page: { after: string; depth: number },
  publishing: boolean, signal: AbortSignal): Promise<Listing> {
  const items: Listing['items'] = [];
  const mappings = new Map<string, FileVideoBinding>();
  const count = page.after ? 1 : page.depth;
  let after = page.after;
  let more = false;
  for (let i = 0; i < count; i++) {
    const params = query({ ...folder, after, limit: String(PAGE_SIZE), ...(publishing ? { video_mappings: '1' } : {}) });
    const result = await request<Listing>('files?' + params, { signal });
    signal.throwIfAborted();
    items.push(...result.items);
    for (const [name, binding] of Object.entries(result.video_mappings ?? {})) mappings.set(name, binding);
    after = result.next_after;
    more = result.more;
    if (!more || !after) break;
  }
  return { items, more, next_after: after, video_mappings: Object.fromEntries(mappings) };
}

// A 202 response only acknowledges submission. Follow just the jobs submitted
// by this browser. Concurrent batches share one timer and one status request.
export function watchFileJobs(onSettled: (jobs: Job[]) => void) {
  const pending = new Map<string, Job>();
  let stopped = false;
  let controller: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let failures = 0;
  let delay = 300;

  function schedule(wait: number) {
    if (!stopped && !document.hidden && !controller && timer === undefined && pending.size) {
      timer = setTimeout(poll, wait);
    }
  }

  function settle(jobs: Job[]) {
    const finished: Job[] = [];
    for (const job of jobs) {
      if (!ACTIVE_JOBS.has(job.state) && pending.delete(job.id)) finished.push(job);
    }
    if (finished.length) onSettled(finished);
  }

  async function poll() {
    timer = undefined;
    if (stopped || document.hidden || controller || !pending.size) return;
    const attempt = new AbortController();
    controller = attempt;
    const { signal } = attempt;
    const deadline = setTimeout(() => attempt.abort(), 12000);
    const batch = [...pending.values()];
    try {
      const statuses = batch.length > 1
        ? (await request<{ jobs: Job[] }>('jobs', { signal })).jobs
        : [];
      const seen = new Set(statuses.map(job => job.id));
      // The recent list is capped at 100. Rotate older jobs through a bounded
      // fallback rather than treating absence as success or fanning out.
      for (const job of batch.filter(j => !seen.has(j.id)).slice(0, 3)) {
        signal.throwIfAborted();
        try {
          statuses.push(await request<Job>('jobs/' + encodeURIComponent(job.id), { signal }));
        } catch (error) {
          if (reason(error) !== 'job_record_unavailable') throw error;
          statuses.push({ ...job, state: 'needs_verification', error_code: reason(error) });
        }
        signal.throwIfAborted();
        pending.delete(job.id);
        pending.set(job.id, job);
      }
      signal.throwIfAborted();
      failures = 0;
      settle(statuses);
      delay = Math.min(3000, delay * 2);
    } catch {
      if (stopped) return;
      delay = 3000;
      if (++failures >= 4) {
        settle(batch.map(job => ({ ...job, state: 'needs_verification', error_code: 'job_record_unavailable' })));
        failures = 0;
      }
    } finally {
      clearTimeout(deadline);
      controller = undefined;
      schedule(delay);
    }
  }

  function visibilityChanged() {
    clearTimeout(timer);
    timer = undefined;
    schedule(0);
  }

  document.addEventListener('visibilitychange', visibilityChanged);
  return {
    track(jobs: Job[]) {
      if (stopped || !jobs.length) return;
      for (const job of jobs) pending.set(job.id, job);
      settle(jobs);
      delay = 300;
      schedule(delay);
    },
    stop() {
      stopped = true;
      controller?.abort();
      clearTimeout(timer);
      pending.clear();
      document.removeEventListener('visibilitychange', visibilityChanged);
    },
  };
}
