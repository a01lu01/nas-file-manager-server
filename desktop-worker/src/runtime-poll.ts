import type { RuntimeSnapshot } from "./types";

type Clock = Pick<Window, "setTimeout" | "clearTimeout">;

// A foreground timer and manual refreshes share one request. A manual change
// supersedes an in-flight response and queues just one fresh read.
export function runtimePoll(
  read: (known: number | null) => Promise<RuntimeSnapshot>,
  render: (snapshot: RuntimeSnapshot) => void,
  clock: Clock = window,
) {
  let timer: number | undefined;
  let disposed = false;
  let visible = false;
  let pending: Promise<void> | undefined;
  let queued = false;
  let known: number | null = null;

  function cancelTimer() {
    if (timer !== undefined) clock.clearTimeout(timer);
    timer = undefined;
  }

  async function drain() {
    do {
      queued = false;
      try {
        const result = await read(known);
        if (!queued && visible && !disposed) {
          render(result);
          known = result.log_revision;
        }
      } catch {
        // Leave the cursor unchanged on transient failures.
      }
    } while (queued && visible && !disposed);
  }

  function refresh(): Promise<void> {
    if (disposed || !visible) return Promise.resolve();
    cancelTimer();
    if (pending) {
      queued = true;
      return pending;
    }
    pending = drain().finally(() => {
      pending = undefined;
      if (disposed || !visible) return;
      if (queued) void refresh();
      else timer = clock.setTimeout(refresh, 2000);
    });
    return pending;
  }

  return {
    refresh,
    show(next: boolean) {
      if (disposed || visible === next) return;
      visible = next;
      if (visible) void refresh();
      else {
        queued = false;
        cancelTimer();
      }
    },
    dispose() {
      disposed = true;
      queued = false;
      cancelTimer();
    },
  };
}
