import { useEffect, useState } from 'react';
import { Copy, Move, Trash2, Upload as UploadIcon, RotateCw, ChevronDown } from 'lucide-react';
import { bytes, post, reason, request, type Job, type Upload } from './api';
import { Empty, ErrorMessage } from './components';
import type { Language, Translate } from './i18n';

const activeJobs = ['queued', 'running', 'stopping'];
const activeUploads = ['preparing', 'registered', 'receiving', 'ready', 'committing', 'cancelling', 'needs_verification'];

export function Tasks({ t, language }: { t: Translate; language: Language }) {
  const [jobs, setJobs] = useState<Job[]>([]);
  const [uploads, setUploads] = useState<Upload[]>([]);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState('');
  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;
    async function load() {
      try {
        const [jobData, uploadData] = await Promise.all([
          request<{ jobs: Job[] }>('jobs', { signal: controller.signal }), request<{ uploads: Upload[] }>('uploads', { signal: controller.signal }),
        ]);
        if (controller.signal.aborted) return;
        setJobs(jobData.jobs); setUploads(uploadData.uploads); setError('');
        if (jobData.jobs.some(job => activeJobs.includes(job.state)) || uploadData.uploads.some(upload => activeUploads.includes(upload.state))) timer = window.setTimeout(load, 3000);
      } catch (error) { if (!controller.signal.aborted) setError(reason(error)); }
      finally { if (!controller.signal.aborted) setLoading(false); }
    }
    void load();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [revision]);
  async function action(endpoint: string) {
    setBusy(endpoint);
    try { await post(endpoint, {}); setRevision(value => value + 1); }
    catch (error) { setError(reason(error)); }
    finally { setBusy(''); }
  }
  const all = [...jobs.map(value => ({ kind: 'job' as const, value })), ...uploads.map(value => ({ kind: 'upload' as const, value }))].sort((a, b) => b.value.updated_ms - a.value.updated_ms);
  return <section className="task-page"><div className="task-toolbar"><button className="button" onClick={() => setRevision(value => value + 1)}><RotateCw size={16} />{t('refresh')}</button></div>
    {error ? <ErrorMessage code={error} t={t} /> : null}
    {!all.length ? <Empty loading={loading}>{t(loading ? 'loading' : 'noTasks')}</Empty> : <div className="task-list">{all.map(({ kind, value }) => {
      const job = kind === 'job' ? value as Job : undefined;
      const upload = kind === 'upload' ? value as Upload : undefined;
      const Icon = job ? { copy: Copy, move: Move, delete: Trash2 }[job.kind] : UploadIcon;
      const active = job ? activeJobs.includes(job.state) : activeUploads.includes(value.state);
      const endpoint = `${job ? 'jobs' : 'uploads'}/${value.id}/cancel`;
      return <article className="task-row" key={value.id}><div className="task-icon"><Icon size={21} /></div><div className="task-body"><div className="task-heading"><strong>{t(job ? { copy: 'typeCopy', move: 'typeMove', delete: 'typeDelete' }[job.kind] : 'typeUpload')}</strong><span className={`status status-${value.state}`}>{t(value.state)}</span></div>
        <p className="task-path">{job ? job.request.source_path : upload!.path}</p>
        <div className="muted">{job ? t('progress', { count: job.confirmed_items, bytes: bytes(job.confirmed_bytes) }) : bytes(upload!.expected_size)}<span className="dot">·</span>{new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' }).format(value.updated_ms)}</div>
        {value.error_code ? <p className="task-error">{t(value.error_code)}</p> : null}
        <details><summary>{t('details')}<ChevronDown size={13} /></summary><div className="task-details"><span>{t('taskID')}</span><code>{value.id}</code>{job?.result?.target_path ? <p>{job.result.target_path}</p> : null}{upload?.final_path ? <p>{upload.final_path}</p> : null}</div></details>
      </div><div className="task-actions">{upload && ['ready', 'committing'].includes(upload.state) ? <button className="button" disabled={!!busy} onClick={() => action(`uploads/${value.id}/complete`)}>{t('finish')}</button> : null}
        {active ? <button className="text-button" disabled={!!busy} onClick={() => action(endpoint)}>{t('cancelTask')}</button> : null}</div></article>;
    })}</div>}
  </section>;
}
