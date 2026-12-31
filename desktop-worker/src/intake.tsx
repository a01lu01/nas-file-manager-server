import { Modal } from "./shell";
import { bytes, shortDuration } from "./model";
import type { T } from "./i18n";
import type { DeskAction, DesktopDecision } from "./types";

export function trayWords(t: T) {
  const keys = [
    "askEach", "yieldConfirmed", "yieldExpired", "yieldPending", "trayShow", "trayResume", "trayExit", "trayIdle", "trayStopped", "trayYield",
    "intakePaused", "pauseHour", "timedPause", "powerBattery", "powerUnknown",
    "offerTitle", "skipJob", "acceptJob", "estimateUnknown", "remainingTime",
    "verification", "assessment", "encoding", "automatic_encoding", "prepare",
    "source", "inspect", "assess", "wait_cpu", "wait_transfer", "wait_yunlong",
    "encode", "verify", "upload", "readback", "report", "convert", "updateCheck",
    "controlFailed", "yieldClosed", "offerGone", "estimateJob",
  ];
  return Object.fromEntries(keys.map(k => [k, t(k)]));
}

export function OfferDialog({offer, t, busy, onDesk}: {
  offer: NonNullable<DesktopDecision["offer"]>; t: T; busy: boolean; onDesk: (a: DeskAction) => void;
}) {
  const send = (action: "accept" | "skip") => !busy && onDesk({action, token: offer.token});
  return <Modal t={t} title={t("offerTitle")} onClose={() => send("skip")}>
    <div className="settings-stack">
      <strong>{t(offer.kind)} · {bytes(offer.bytes)} · {offer.processor}</strong>
      <span>{t("estimateJob")}　{offer.eta
        ? shortDuration(offer.eta.low * 1000) + " – " + shortDuration(offer.eta.high * 1000)
        : t("estimateUnknown")}</span>
      <p className="muted">{t("decideBy", {time: new Date(offer.expires).toLocaleTimeString()})}</p>
    </div>
    <div className="modal-actions">
      <button type="button" className="button" disabled={busy} onClick={() => send("skip")}>{t("skipJob")}</button>
      <button type="button" className="primary" disabled={busy} onClick={() => send("accept")}>{t("acceptJob")}</button>
    </div>
  </Modal>;
}
