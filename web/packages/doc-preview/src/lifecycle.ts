import { ReaderError } from './doc-types';
/** Owns only resources created by this mount. Cleanup is safe before/during/after ready. */
export class Lifetime {
  readonly controller = new AbortController();
  private cleanup: Array<() => void> = [];
  get signal() { return this.controller.signal; }
  add(fn: () => void) { if (this.signal.aborted) fn(); else this.cleanup.push(fn); }
  check() { if (this.signal.aborted) throw new ReaderError('cancelled'); }
  dispose() {
    if (this.signal.aborted) return;
    this.controller.abort();
    for (const fn of this.cleanup.splice(0).reverse()) { try { fn(); } catch { /* cleanup must continue */ } }
  }
  listen(target: EventTarget, type: string, callback: EventListener) {
    target.addEventListener(type, callback); this.add(() => target.removeEventListener(type, callback));
  }
  yield(): Promise<void> {
    this.check();
    return new Promise((resolve,reject) => {
      const done = () => { this.signal.removeEventListener('abort',abort); resolve(); };
      const timer = setTimeout(done,0);
      const abort = () => { clearTimeout(timer); reject(new ReaderError('cancelled')); };
      this.signal.addEventListener('abort',abort,{once:true});
    });
  }
}
