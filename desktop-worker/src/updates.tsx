import { useCallback, useEffect, useRef, useState } from "react";
import { invoke, isTauri } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import {
  installing,
  installText,
  type Installation,
  updateNotes,
  updateWords,
  type Update,
} from "../../worker/console/src/updates";
import type { T } from "./i18n";
import type { Locale } from "./types";
import { bytes } from "./model";
import { trayWords } from "./intake";
import { Modal } from "./shell";

type View = { pending?: "loading" | "updateDownloading"; error?: string; result?: Update };

export function UpdateDialog({
  view,
  run,
  close,
  t,
  locale,
  state,
  install,
  dirty,
  running,
  jobs,
}: {
  state?: Installation;
  install?: (action: string) => void;
  dirty?: boolean;
  running?: boolean;
  jobs?: boolean;
  view: View;
  run: (ticket?: string) => void;
  close: () => void;
  t: T;
  locale: Locale;
}) {
  const { pending, error, result } = view;
  const inProgress = installing(state);
  const offer = result?.status === "available" && !!result.ticket;
  const dismiss = () => {
    if (!inProgress) close();
  };
  return (
    <Modal title={t("updateCheck")} onClose={dismiss} t={t}>
      <div className="settings-stack update-summary" role="status">
        {state && state.phase !== "idle" && <strong>{t(installText(state), { n: state.percent })}</strong>}
        {offer && !inProgress && !result.auto && <p>{t("update_signature")}</p>}
        {offer && result.auto && !running && <p>{t("update_stopped")}</p>}
        {offer && dirty && <p>{t("installDirty")}</p>}
        {pending && <p>{t(pending)}</p>}
        {error && <div className="settings-banner settings-banner-warning">{t(error)}</div>}
        {result && (
          <>
            <span className="muted">
              {t(result.channel === "internal" ? "updateInternal" : "updateOfficial")} ·{" "}
              {t("updateCurrent", { version: result.current, build: result.currentBuild })}
            </span>
            {result.status === "latest" ? (
              <strong>{t("updateLatest")}</strong>
            ) : result.status === "incompatible" ? (
              <strong>{t("updateMin", { version: result.minimumVersion })}</strong>
            ) : result.status === "downloaded" ? (
              <>
                <strong>{t("updateSaved")}</strong>
                <span>{result.file}</span>
              </>
            ) : (
              <>
                <strong>
                  {t("updateAvailable", { version: result.version, build: result.build })} ·{" "}
                  {bytes(result.sizeBytes)}
                </strong>
                <p>{updateNotes(result, locale)}</p>
              </>
            )}
          </>
        )}
      </div>
      <div className="modal-actions">
        {inProgress ? (
          <button
            className="button"
            disabled={state?.phase === "switching" || state?.phase === "cancelling"}
            onClick={() => install?.("cancel")}
          >
            {t("installCancel")}
          </button>
        ) : (
          <button type="button" className="button" onClick={dismiss}>
            {t(offer ? "installDismiss" : "close")}
          </button>
        )}
        {!inProgress && error && (
          <button type="button" className="primary" onClick={() => run()}>
            {t("updateCheck")}
          </button>
        )}
        {offer && !inProgress && result.auto && running && (
          <button type="button" className="primary" disabled={dirty} onClick={() => install?.("start")}>
            {t(jobs ? "installLater" : "installNow")}
          </button>
        )}
        {!inProgress && result?.status === "available" && result.ticket && (
          <button type="button" className="button" onClick={() => run(result.ticket)}>
            {t("updateDownload")}
          </button>
        )}
      </div>
    </Modal>
  );
}

// Mounted at the shell level so tray requests don't navigate away from an
// unsaved form. Closing a download hides it without starting another transfer.
export function useWorkerUpdate(locale: Locale, t: T, dirty: boolean, running: boolean, jobs: boolean) {
  const [visible, show] = useState(false);
  const [view, set] = useState<View>({});
  const active = useRef(false);
  const [state, status] = useState<Installation>();
  const ticket = view.result?.ticket;
  const request = useRef(false);
  const install = useCallback(
    async (action: string) => {
      if ((request.current && action !== "cancel") || (dirty && (action === "start" || action === "commit")))
        return;
      request.current = true;
      try {
        const result = await invoke<Installation>("install_update", { action, ticket: ticket ?? null });
        status(result);
      } catch (err) {
        const code = String(err);
        if (action !== "status" || code === "update_stopped") {
          status({
            phase: "failed",
            percent: 0,
            reason: Object.hasOwn(updateWords, code) ? code : "update_helper",
          });
        }
      } finally {
        request.current = false;
      }
    },
    [ticket, dirty],
  );
  useEffect(() => {
    if (!isTauri() || !visible || view.pending) return;
    if (!running) {
      if (installing(state) && state?.phase !== "switching")
        status({ phase: "failed", percent: 0, reason: "update_stopped" });
      return;
    }
    if (!state) {
      void install("status");
      return;
    }
    if (!installing(state)) return;
    const id = setInterval(
      () => void install(state.phase === "ready" && !dirty && ticket ? "commit" : "status"),
      850,
    );
    return () => clearInterval(id);
  }, [state, visible, view.pending, install, running, dirty, ticket]);
  const run = useCallback(
    async (ticket?: string) => {
      show(true);
      if (active.current || request.current || installing(state)) return;
      status(undefined);
      active.current = true;
      set({ pending: ticket ? "updateDownloading" : "loading" });
      try {
        const result = await invoke<Update>("worker_update", { ticket: ticket ?? null });
        set({ result });
      } catch (error) {
        const code = String(error);
        set({ error: Object.hasOwn(updateWords, code) ? code : "update_helper" });
      } finally {
        active.current = false;
        if (ticket) show(true);
      }
    },
    [state],
  );
  useEffect(() => {
    if (!isTauri()) return;
    void invoke("update_menu_locale", { labels: trayWords(t) }).catch(() => {});
  }, [locale, t]);
  useEffect(() => {
    if (!isTauri()) return;
    let mounted = true;
    const subscription = listen("nfm-check-updates", () => {
      if (mounted) void run();
    });
    return () => {
      mounted = false;
      void subscription.then((unlisten) => unlisten());
    };
  }, [run]);
  return {
    open: () => void run(),
    dialog: visible && (
      <UpdateDialog
        view={view}
        state={state}
        install={install}
        dirty={dirty}
        running={running}
        jobs={jobs}
        run={run}
        close={() => show(false)}
        t={t}
        locale={locale}
      />
    ),
  };
}
