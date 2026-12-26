import { useCallback, useEffect, useRef, useState } from "react";
import { invoke, isTauri } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import { updateNotes, updateWords, type Update } from "../../worker/console/src/updates";
import type { T } from "./i18n";
import type { Locale } from "./types";
import { bytes } from "./model";
import { Modal } from "./shell";

type View = { pending?: "loading" | "updateDownloading"; error?: string; result?: Update };

export function UpdateDialog({ view, run, close, t, locale }: {
  view: View; run: (ticket?: string) => void; close: () => void; t: T; locale: Locale;
}) {
  const { pending, error, result } = view;
  return (
    <Modal title={t("updateCheck")} onClose={close} t={t}>
      <div className="settings-stack update-summary" role="status">
        {pending && <p>{t(pending)}</p>}
        {error && <div className="settings-banner settings-banner-warning">{t(error)}</div>}
        {result && (
          <>
            <span className="muted">
              {t(result.channel === "internal" ? "updateInternal" : "updateOfficial")} ·{" "}
              {t("updateCurrent", { version: result.current, build: result.currentBuild })}
            </span>
            {result.status === "latest" ? <strong>{t("updateLatest")}</strong>
              : result.status === "incompatible" ? <strong>{t("updateMin", { version: result.minimumVersion })}</strong>
              : result.status === "downloaded" ? (
                <><strong>{t("updateSaved")}</strong><span>{result.file}</span></>
              ) : (
                <>
                  <strong>{t("updateAvailable", { version: result.version, build: result.build })} · {bytes(result.sizeBytes)}</strong>
                  <p>{updateNotes(result, locale)}</p>
                </>
              )}
          </>
        )}
      </div>
      <div className="modal-actions">
        <button type="button" className="button" onClick={close}>{t("close")}</button>
        {error && <button type="button" className="primary" onClick={() => run()}>{t("updateCheck")}</button>}
        {result?.status === "available" && result.ticket && (
          <button type="button" className="primary" onClick={() => run(result.ticket)}>{t("updateDownload")}</button>
        )}
      </div>
    </Modal>
  );
}

// Mounted at the shell level so tray requests don't navigate away from an
// unsaved form. Closing a download hides it without starting another transfer.
export function useWorkerUpdate(locale: Locale, t: T) {
  const [visible, show] = useState(false);
  const [view, set] = useState<View>({});
  const active = useRef(false);
  const run = useCallback(async (ticket?: string) => {
    show(true);
    if (active.current) return;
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
  }, []);
  useEffect(() => {
    if (!isTauri()) return;
    void invoke("update_menu_locale", { locale }).catch(() => {});
  }, [locale]);
  useEffect(() => {
    if (!isTauri()) return;
    let mounted = true;
    const subscription = listen("nfm-check-updates", () => { if (mounted) void run(); });
    return () => {
      mounted = false;
      void subscription.then(unlisten => unlisten());
    };
  }, [run]);
  return {
    open: () => void run(),
    dialog: visible && <UpdateDialog view={view} run={run} close={() => show(false)} t={t} locale={locale} />,
  };
}
